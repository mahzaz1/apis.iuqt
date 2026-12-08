package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type archiveStore struct {
	fakeChatStore
	convs    map[string]*model.Conversation
	archived map[string]bool // userHex:convHex
	pinned   map[string]bool
}

func newArchiveStore(convs ...*model.Conversation) *archiveStore {
	m := map[string]*model.Conversation{}
	for _, c := range convs {
		cp := *c
		m[c.ID.Hex()] = &cp
	}
	return &archiveStore{
		convs:    m,
		archived: map[string]bool{},
		pinned:   map[string]bool{},
	}
}

func (s *archiveStore) key(userID, conversationID bson.ObjectID) string {
	return userID.Hex() + ":" + conversationID.Hex()
}

func (s *archiveStore) FindConversationByID(_ context.Context, id bson.ObjectID) (*model.Conversation, error) {
	c, ok := s.convs[id.Hex()]
	if !ok {
		return nil, ErrConversationNotFound
	}
	cp := *c
	return &cp, nil
}

func (s *archiveStore) SetConversationArchived(_ context.Context, userID, conversationID bson.ObjectID, archived bool) error {
	s.archived[s.key(userID, conversationID)] = archived
	return nil
}

func (s *archiveStore) SetConversationPinned(_ context.Context, userID, conversationID bson.ObjectID, pinned bool) error {
	s.pinned[s.key(userID, conversationID)] = pinned
	return nil
}

func (s *archiveStore) ListConversationsByUser(_ context.Context, userID bson.ObjectID, _, _ int64, archivedOnly bool) ([]chatrepo.ListedConversation, int64, error) {
	var out []chatrepo.ListedConversation
	for _, c := range s.convs {
		if !containsOID(c.Participants, userID) {
			continue
		}
		isArchived := s.archived[s.key(userID, c.ID)]
		if archivedOnly != isArchived {
			continue
		}
		out = append(out, chatrepo.ListedConversation{
			Conversation: *c,
			Pinned:       s.pinned[s.key(userID, c.ID)],
		})
	}
	// Pinned first, then others (stable enough for tests).
	if !archivedOnly {
		pinnedRows := make([]chatrepo.ListedConversation, 0, len(out))
		rest := make([]chatrepo.ListedConversation, 0, len(out))
		for _, row := range out {
			if row.Pinned {
				pinnedRows = append(pinnedRows, row)
			} else {
				rest = append(rest, row)
			}
		}
		out = append(pinnedRows, rest...)
	}
	return out, int64(len(out)), nil
}

func containsOID(ids []bson.ObjectID, id bson.ObjectID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func TestArchiveIsPerUser(t *testing.T) {
	t.Parallel()
	a, b := bson.NewObjectID(), bson.NewObjectID()
	convID := bson.NewObjectID()
	now := time.Now().UTC()
	store := newArchiveStore(&model.Conversation{
		ID: convID, Type: model.ConversationTypePrivate,
		Participants: []bson.ObjectID{a, b},
		CreatedAt:    now, UpdatedAt: now,
	})
	svc := &Service{chat: store}

	res, err := svc.ArchiveConversation(context.Background(), a, convID.Hex())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Archived || res.ConversationID != convID.Hex() {
		t.Fatalf("archive response=%#v", res)
	}
	if !store.archived[store.key(a, convID)] {
		t.Fatal("expected A archived")
	}
	if store.archived[store.key(b, convID)] {
		t.Fatal("B must not be archived when A archives")
	}

	mainA, totalA, err := store.ListConversationsByUser(context.Background(), a, 50, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if totalA != 0 || len(mainA) != 0 {
		t.Fatalf("A main inbox should be empty, total=%d", totalA)
	}
	archA, totalArch, err := store.ListConversationsByUser(context.Background(), a, 50, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if totalArch != 1 || len(archA) != 1 {
		t.Fatalf("A archived list total=%d", totalArch)
	}

	_, totalB, err := store.ListConversationsByUser(context.Background(), b, 50, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if totalB != 1 {
		t.Fatalf("B should still see chat in main inbox, total=%d", totalB)
	}

	un, err := svc.UnarchiveConversation(context.Background(), a, convID.Hex())
	if err != nil {
		t.Fatal(err)
	}
	if un.Archived {
		t.Fatal("expected archived=false after unarchive")
	}
	_, totalA2, err := store.ListConversationsByUser(context.Background(), a, 50, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if totalA2 != 1 {
		t.Fatalf("after unarchive A should see chat again, total=%d", totalA2)
	}
}

func TestArchiveForbiddenForOutsider(t *testing.T) {
	t.Parallel()
	a, b, c := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	convID := bson.NewObjectID()
	store := newArchiveStore(&model.Conversation{
		ID: convID, Type: model.ConversationTypePrivate,
		Participants: []bson.ObjectID{a, b},
	})
	svc := &Service{chat: store}
	_, err := svc.ArchiveConversation(context.Background(), c, convID.Hex())
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
}

func TestPinIsPerUserAndSortsFirst(t *testing.T) {
	t.Parallel()
	a, b := bson.NewObjectID(), bson.NewObjectID()
	older := bson.NewObjectID()
	newer := bson.NewObjectID()
	now := time.Now().UTC()
	store := newArchiveStore(
		&model.Conversation{
			ID: older, Type: model.ConversationTypePrivate,
			Participants:  []bson.ObjectID{a, b},
			LastMessageAt: ptrTime(now.Add(-time.Hour)),
			CreatedAt:     now, UpdatedAt: now,
		},
		&model.Conversation{
			ID: newer, Type: model.ConversationTypePrivate,
			Participants:  []bson.ObjectID{a, b},
			LastMessageAt: ptrTime(now),
			CreatedAt:     now, UpdatedAt: now,
		},
	)
	svc := &Service{chat: store}

	res, err := svc.PinConversation(context.Background(), a, older.Hex())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Pinned {
		t.Fatal("expected pinned=true")
	}
	if store.pinned[store.key(b, older)] {
		t.Fatal("B must not be pinned when A pins")
	}

	listed, total, err := store.ListConversationsByUser(context.Background(), a, 50, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(listed) != 2 {
		t.Fatalf("expected 2 chats, got total=%d len=%d", total, len(listed))
	}
	if listed[0].Conversation.ID != older || !listed[0].Pinned {
		t.Fatalf("pinned chat should be first, got %#v", listed[0])
	}

	un, err := svc.UnpinConversation(context.Background(), a, older.Hex())
	if err != nil {
		t.Fatal(err)
	}
	if un.Pinned {
		t.Fatal("expected pinned=false")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
