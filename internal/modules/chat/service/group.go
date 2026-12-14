package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CreateGroupInput is the authenticated create-group command.
type CreateGroupInput struct {
	CreatorID    bson.ObjectID
	Name         string
	Description  string
	ImageMediaID string
	MemberIDs    []string
}

// UpdateGroupInput is the authenticated update-group-meta command.
type UpdateGroupInput struct {
	ActorID        bson.ObjectID
	ConversationID string
	Name           *string
	Description    *string
	ImageMediaID   *string
	ClearImage     bool
}

// GroupMembersInput adds members to a group.
type GroupMembersInput struct {
	ActorID        bson.ObjectID
	ConversationID string
	MemberIDs      []string
}

// GroupMemberActionInput removes a member or changes a role.
type GroupMemberActionInput struct {
	ActorID        bson.ObjectID
	ConversationID string
	UserID         string
	Role           string
}

// LeaveGroupInput is the authenticated leave-group command.
type LeaveGroupInput struct {
	ActorID        bson.ObjectID
	ConversationID string
}

// GroupMemberResponse is one member in group API responses.
type GroupMemberResponse struct {
	UserID       string     `json:"user_id"`
	Role         string     `json:"role"`
	JoinedAt     time.Time  `json:"joined_at"`
	LeftAt       *time.Time `json:"left_at,omitempty"`
	Username     *string    `json:"username"`
	DisplayName  *string    `json:"display_name"`
	Nickname     *string    `json:"nickname,omitempty"`
	ProfileImage *string    `json:"profile_image"`
	Online       bool       `json:"online"`
	LastSeenAt   *time.Time `json:"last_seen_at,omitempty"`
}

// SetGroupNicknameInput sets the actor's own nickname inside a group.
type SetGroupNicknameInput struct {
	ActorID        bson.ObjectID
	ConversationID string
	Nickname       string
}

// GroupResponse is the API representation of a group conversation.
type GroupResponse struct {
	ID            string                `json:"id"`
	Type          string                `json:"type"`
	Name          string                `json:"name"`
	Description   string                `json:"description,omitempty"`
	ImageMediaID  *string               `json:"image_media_id,omitempty"`
	ImageURL      *string               `json:"image_url,omitempty"`
	CreatedBy     string                `json:"created_by"`
	Members       []GroupMemberResponse `json:"members"`
	Participants  []string              `json:"participants"`
	MyRole        string                `json:"my_role"`
	CanMessage    bool                  `json:"can_message"`
	Active        bool                  `json:"active"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	LastMessageAt *time.Time            `json:"last_message_at,omitempty"`
	Created       bool                  `json:"created,omitempty"`
	// ActorID / ChangedUserIDs are set on live socket membership events only.
	ActorID        string   `json:"actor_id,omitempty"`
	ChangedUserIDs []string `json:"changed_user_ids,omitempty"`
}

// PersonalizeForViewer returns a shallow copy with my_role / can_message for viewerID.
// Used when the same group snapshot is broadcast to many socket recipients.
func (g *GroupResponse) PersonalizeForViewer(viewerID string) *GroupResponse {
	if g == nil {
		return nil
	}
	out := *g
	out.MyRole = ""
	out.CanMessage = false
	if viewerID == "" {
		return &out
	}
	for _, m := range g.Members {
		if m.UserID != viewerID {
			continue
		}
		if m.LeftAt == nil {
			out.MyRole = m.Role
			out.CanMessage = g.Active
		}
		break
	}
	return &out
}

// CreateGroup creates a new group with the creator as admin.
func (s *Service) CreateGroup(ctx context.Context, in CreateGroupInput) (*GroupResponse, error) {
	name, err := normalizeGroupName(in.Name)
	if err != nil {
		return nil, err
	}
	description, err := normalizeGroupDescription(in.Description)
	if err != nil {
		return nil, err
	}

	memberIDs, err := parseUniqueObjectIDs(in.MemberIDs, "member_ids")
	if err != nil {
		return nil, err
	}
	for _, id := range memberIDs {
		if id == in.CreatorID {
			return nil, fmt.Errorf("%w: member_ids must not include the creator", ErrInvalidInput)
		}
	}
	if 1+len(memberIDs) > model.MaxGroupMembers {
		return nil, fmt.Errorf("%w: group may have at most %d members", ErrInvalidInput, model.MaxGroupMembers)
	}

	var imageMediaID *bson.ObjectID
	if strings.TrimSpace(in.ImageMediaID) != "" {
		oid, err := s.validateGroupImage(ctx, in.CreatorID, in.ImageMediaID)
		if err != nil {
			return nil, err
		}
		imageMediaID = &oid
	}

	now := time.Now().UTC()
	members := []model.GroupMember{{
		UserID:   in.CreatorID,
		Role:     model.GroupRoleAdmin,
		JoinedAt: now,
	}}
	participants := []bson.ObjectID{in.CreatorID}

	for _, memberID := range memberIDs {
		user, err := s.users.FindByID(ctx, memberID)
		if err != nil {
			return nil, err
		}
		if user == nil {
			return nil, ErrUserNotFound
		}
		friends, err := s.chat.AreFriends(ctx, in.CreatorID, memberID)
		if err != nil {
			return nil, err
		}
		if !friends {
			return nil, ErrNotFriends
		}
		members = append(members, model.GroupMember{
			UserID:   memberID,
			Role:     model.GroupRoleMember,
			JoinedAt: now,
		})
		participants = append(participants, memberID)
	}

	active := true
	conv, err := s.chat.CreateGroupConversation(ctx, &model.Conversation{
		Type:         model.ConversationTypeGroup,
		Name:         name,
		Description:  description,
		ImageMediaID: imageMediaID,
		CreatedBy:    in.CreatorID,
		Participants: participants,
		Members:      members,
		Active:       &active,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if err != nil {
		return nil, err
	}
	resp, err := s.buildGroupResponse(ctx, conv, in.CreatorID)
	if err != nil {
		return nil, err
	}
	resp.Created = true
	return resp, nil
}

// GetGroup returns group details.
// Active groups are publicly viewable to any authenticated user (open join).
// Inactive groups still require prior membership / access.
func (s *Service) GetGroup(ctx context.Context, userID bson.ObjectID, conversationID string) (*GroupResponse, error) {
	conv, err := s.loadGroupConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsActive() {
		if conv, err = s.authorizeConversationAccess(ctx, conv, userID); err != nil {
			return nil, err
		}
	}
	return s.buildGroupResponse(ctx, conv, userID)
}

// UpdateGroup updates group metadata (admin only).
func (s *Service) UpdateGroup(ctx context.Context, in UpdateGroupInput) (*GroupResponse, error) {
	conv, err := s.loadActiveGroup(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsAdmin(in.ActorID) {
		return nil, ErrForbidden
	}

	var name *string
	if in.Name != nil {
		normalized, err := normalizeGroupName(*in.Name)
		if err != nil {
			return nil, err
		}
		name = &normalized
	}
	var description *string
	if in.Description != nil {
		normalized, err := normalizeGroupDescription(*in.Description)
		if err != nil {
			return nil, err
		}
		description = &normalized
	}

	var imageMediaID *bson.ObjectID
	clearImage := in.ClearImage
	if in.ImageMediaID != nil {
		raw := strings.TrimSpace(*in.ImageMediaID)
		if raw == "" {
			clearImage = true
		} else {
			oid, err := s.validateGroupImage(ctx, in.ActorID, raw)
			if err != nil {
				return nil, err
			}
			imageMediaID = &oid
			clearImage = false
		}
	}

	updated, err := s.chat.UpdateGroupMeta(ctx, conv.ID, name, description, imageMediaID, clearImage)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

// AddGroupMembers adds any existing users to the group (admin only; no friends gate).
// Users who previously left can be re-added (clears left_at).
// If the group is inactive (everyone left), the creator or a former admin may
// reopen it by adding members; the actor is restored as an active admin.
// Prefer JoinGroup for self-join — this rejects adding yourself.
func (s *Service) AddGroupMembers(ctx context.Context, in GroupMembersInput) (*GroupResponse, error) {
	conv, err := s.loadGroupConversation(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}

	reopening := !conv.IsActive()
	if reopening {
		if !canReopenGroup(conv, in.ActorID) {
			return nil, ErrForbidden
		}
	} else if !conv.IsAdmin(in.ActorID) {
		return nil, ErrForbidden
	}

	memberIDs, err := parseUniqueObjectIDs(in.MemberIDs, "member_ids")
	if err != nil {
		return nil, err
	}
	if len(memberIDs) == 0 {
		return nil, fmt.Errorf("%w: member_ids is required", ErrInvalidInput)
	}

	participants := append([]bson.ObjectID{}, conv.Participants...)
	members := append([]model.GroupMember{}, conv.Members...)
	now := time.Now().UTC()

	if reopening || !conv.IsActiveMember(in.ActorID) {
		// Ensure acting admin is an active admin again when reopening / self-healing.
		members = restoreActiveAdmin(members, participants, in.ActorID, now)
		if !isParticipant(participants, in.ActorID) {
			participants = append(participants, in.ActorID)
		}
	}

	activeCount := 0
	for _, m := range members {
		if m.IsActive() {
			activeCount++
		}
	}

	for _, memberID := range memberIDs {
		if memberID == in.ActorID {
			return nil, fmt.Errorf("%w: cannot add yourself; use join", ErrInvalidInput)
		}
		alreadyActive := false
		for _, m := range members {
			if m.UserID == memberID && m.IsActive() {
				alreadyActive = true
				break
			}
		}
		if alreadyActive {
			return nil, fmt.Errorf("%w: user is already a member", ErrInvalidInput)
		}
		if s.users != nil {
			user, err := s.users.FindByID(ctx, memberID)
			if err != nil {
				return nil, err
			}
			if user == nil {
				return nil, ErrUserNotFound
			}
		}

		rejoined := false
		for i := range members {
			if members[i].UserID == memberID {
				members[i].Role = model.GroupRoleMember
				members[i].JoinedAt = now
				members[i].LeftAt = nil
				rejoined = true
				break
			}
		}
		if !rejoined {
			if !isParticipant(participants, memberID) {
				participants = append(participants, memberID)
			}
			members = append(members, model.GroupMember{
				UserID:   memberID,
				Role:     model.GroupRoleMember,
				JoinedAt: now,
			})
		}
		activeCount++
	}

	if activeCount > model.MaxGroupMembers {
		return nil, fmt.Errorf("%w: group may have at most %d members", ErrInvalidInput, model.MaxGroupMembers)
	}

	updated, err := s.chat.ReplaceGroupMembership(ctx, conv.ID, participants, members, true)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

// JoinGroup lets any authenticated user join an active group by ID (open join).
// Soft-left members are restored. Already-active members get an idempotent success.
func (s *Service) JoinGroup(ctx context.Context, actorID bson.ObjectID, conversationID string) (*GroupResponse, error) {
	conv, err := s.loadGroupConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsActive() {
		return nil, fmt.Errorf("%w: group is inactive", ErrForbidden)
	}
	if conv.IsActiveMember(actorID) {
		return s.buildGroupResponse(ctx, conv, actorID)
	}

	participants := append([]bson.ObjectID{}, conv.Participants...)
	members := append([]model.GroupMember{}, conv.Members...)
	now := time.Now().UTC()

	activeCount := 0
	for _, m := range members {
		if m.IsActive() {
			activeCount++
		}
	}

	rejoined := false
	for i := range members {
		if members[i].UserID == actorID {
			members[i].Role = model.GroupRoleMember
			members[i].JoinedAt = now
			members[i].LeftAt = nil
			rejoined = true
			break
		}
	}
	if !rejoined {
		if !isParticipant(participants, actorID) {
			participants = append(participants, actorID)
		}
		members = append(members, model.GroupMember{
			UserID:   actorID,
			Role:     model.GroupRoleMember,
			JoinedAt: now,
		})
	}
	activeCount++

	if activeCount > model.MaxGroupMembers {
		return nil, fmt.Errorf("%w: group may have at most %d members", ErrInvalidInput, model.MaxGroupMembers)
	}

	updated, err := s.chat.ReplaceGroupMembership(ctx, conv.ID, participants, members, true)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, actorID)
}

func canReopenGroup(conv *model.Conversation, actorID bson.ObjectID) bool {
	if conv == nil {
		return false
	}
	if conv.CreatedBy == actorID {
		return true
	}
	m, ok := conv.FindMember(actorID)
	return ok && m.Role == model.GroupRoleAdmin
}

func restoreActiveAdmin(members []model.GroupMember, participants []bson.ObjectID, userID bson.ObjectID, now time.Time) []model.GroupMember {
	out := append([]model.GroupMember{}, members...)
	for i := range out {
		if out[i].UserID == userID {
			out[i].Role = model.GroupRoleAdmin
			out[i].LeftAt = nil
			if out[i].JoinedAt.IsZero() {
				out[i].JoinedAt = now
			}
			return out
		}
	}
	return append(out, model.GroupMember{
		UserID:   userID,
		Role:     model.GroupRoleAdmin,
		JoinedAt: now,
	})
}

// RemoveGroupMember soft-removes another member (admin only).
// The user stays on Participants so the thread remains in their inbox with can_message=false.
func (s *Service) RemoveGroupMember(ctx context.Context, in GroupMemberActionInput) (*GroupResponse, error) {
	conv, err := s.loadActiveGroup(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsAdmin(in.ActorID) {
		return nil, ErrForbidden
	}

	targetID, err := parseObjectID(in.UserID, "user_id")
	if err != nil {
		return nil, err
	}
	if targetID == in.ActorID {
		return nil, fmt.Errorf("%w: use leave to remove yourself", ErrInvalidInput)
	}
	if !conv.IsActiveMember(targetID) {
		return nil, ErrUserNotFound
	}

	if conv.IsAdmin(targetID) && conv.ActiveAdminCount() <= 1 {
		return nil, fmt.Errorf("%w: cannot remove the last admin", ErrInvalidInput)
	}

	now := time.Now().UTC()
	members := markMemberLeft(conv.Members, targetID, now)
	updated, err := s.chat.ReplaceGroupMembership(ctx, conv.ID, conv.Participants, members, true)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

// LeaveGroup soft-leaves the actor from the group.
// The conversation stays in their inbox with can_message=false (same idea as unfriend).
// Calling leave again after already leaving is an idempotent success.
func (s *Service) LeaveGroup(ctx context.Context, in LeaveGroupInput) (*GroupResponse, error) {
	conv, err := s.loadGroupConversation(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if !isParticipant(conv.Participants, in.ActorID) {
		if _, ok := conv.FindMember(in.ActorID); !ok {
			touched, touchErr := s.chat.UserTouchedGroup(ctx, in.ActorID, conv.ID)
			if touchErr != nil {
				return nil, touchErr
			}
			if !touched {
				return nil, ErrForbidden
			}
			healed, healErr := s.chat.EnsureSoftLeftGroupMember(ctx, conv.ID, in.ActorID)
			if healErr == nil && healed != nil {
				return s.buildGroupResponse(ctx, healed, in.ActorID)
			}
			return nil, ErrForbidden
		}
	}

	// Already left / removed: return current state (can_message=false) instead of 403.
	if !conv.IsActiveMember(in.ActorID) {
		return s.buildGroupResponse(ctx, conv, in.ActorID)
	}
	if !conv.IsActive() {
		return s.buildGroupResponse(ctx, conv, in.ActorID)
	}

	now := time.Now().UTC()
	members := markMemberLeft(conv.Members, in.ActorID, now)

	active := true
	remainingActive := 0
	for _, m := range members {
		if m.IsActive() {
			remainingActive++
		}
	}
	if remainingActive == 0 {
		active = false
	} else if conv.IsAdmin(in.ActorID) && countActiveAdmins(members) == 0 {
		// Promote earliest-joined remaining active member.
		earliestIdx := -1
		for i := range members {
			if !members[i].IsActive() {
				continue
			}
			if earliestIdx < 0 || members[i].JoinedAt.Before(members[earliestIdx].JoinedAt) {
				earliestIdx = i
			}
		}
		if earliestIdx >= 0 {
			members[earliestIdx].Role = model.GroupRoleAdmin
		}
	}

	updated, err := s.chat.ReplaceGroupMembership(ctx, conv.ID, conv.Participants, members, active)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

// SetGroupMemberRole promotes or demotes a member (admin only).
func (s *Service) SetGroupMemberRole(ctx context.Context, in GroupMemberActionInput) (*GroupResponse, error) {
	conv, err := s.loadActiveGroup(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsAdmin(in.ActorID) {
		return nil, ErrForbidden
	}

	role := strings.TrimSpace(in.Role)
	if role != model.GroupRoleAdmin && role != model.GroupRoleMember {
		return nil, fmt.Errorf("%w: role must be %q or %q", ErrInvalidInput, model.GroupRoleAdmin, model.GroupRoleMember)
	}

	targetID, err := parseObjectID(in.UserID, "user_id")
	if err != nil {
		return nil, err
	}
	if !conv.IsActiveMember(targetID) {
		return nil, ErrUserNotFound
	}

	members := append([]model.GroupMember{}, conv.Members...)
	found := false
	for i := range members {
		if members[i].UserID == targetID && members[i].IsActive() {
			if members[i].Role == model.GroupRoleAdmin && role == model.GroupRoleMember && countActiveAdmins(members) <= 1 {
				return nil, fmt.Errorf("%w: cannot demote the last admin", ErrInvalidInput)
			}
			members[i].Role = role
			found = true
			break
		}
	}
	if !found {
		return nil, ErrUserNotFound
	}

	updated, err := s.chat.ReplaceGroupMembership(ctx, conv.ID, conv.Participants, members, true)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

// ListGroupRecipientIDs returns active group members excluding the sender.
func (s *Service) ListGroupRecipientIDs(ctx context.Context, conversationID string, excludeSender bson.ObjectID) ([]bson.ObjectID, error) {
	conv, err := s.loadActiveGroup(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	out := make([]bson.ObjectID, 0, len(conv.Members))
	for _, id := range conv.ActiveMemberIDs() {
		if id != excludeSender {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *Service) loadGroupConversation(ctx context.Context, conversationID string) (*model.Conversation, error) {
	oid, err := parseObjectID(conversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	conv, err := s.chat.FindConversationByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if conv == nil || conv.Type != model.ConversationTypeGroup {
		return nil, ErrConversationNotFound
	}
	return conv, nil
}

func (s *Service) loadActiveGroup(ctx context.Context, conversationID string) (*model.Conversation, error) {
	conv, err := s.loadGroupConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if !conv.IsActive() {
		return nil, ErrConversationNotFound
	}
	return conv, nil
}

func (s *Service) validateGroupImage(ctx context.Context, ownerID bson.ObjectID, mediaIDRaw string) (bson.ObjectID, error) {
	mediaID, err := parseObjectID(mediaIDRaw, "image_media_id")
	if err != nil {
		return bson.ObjectID{}, err
	}
	if s.media == nil {
		return bson.ObjectID{}, fmt.Errorf("media lookup is not configured")
	}
	media, err := s.media.FindByID(ctx, mediaID)
	if err != nil {
		return bson.ObjectID{}, err
	}
	if media == nil {
		return bson.ObjectID{}, ErrMediaNotFound
	}
	if media.OwnerID != ownerID {
		return bson.ObjectID{}, ErrForbidden
	}
	if media.Category != mediamodel.CategoryImage {
		return bson.ObjectID{}, fmt.Errorf("%w: image_media_id must reference an image", ErrInvalidInput)
	}
	return mediaID, nil
}

func normalizeGroupName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(trimmed) > model.MaxGroupNameLength {
		return "", fmt.Errorf("%w: name must be at most %d characters", ErrInvalidInput, model.MaxGroupNameLength)
	}
	return trimmed, nil
}

func normalizeGroupDescription(description string) (string, error) {
	trimmed := strings.TrimSpace(description)
	if utf8.RuneCountInString(trimmed) > model.MaxGroupDescLength {
		return "", fmt.Errorf("%w: description must be at most %d characters", ErrInvalidInput, model.MaxGroupDescLength)
	}
	return trimmed, nil
}

func countActiveAdmins(members []model.GroupMember) int {
	n := 0
	for _, m := range members {
		if m.IsActive() && m.Role == model.GroupRoleAdmin {
			n++
		}
	}
	return n
}

func markMemberLeft(members []model.GroupMember, userID bson.ObjectID, leftAt time.Time) []model.GroupMember {
	out := append([]model.GroupMember{}, members...)
	for i := range out {
		if out[i].UserID == userID && out[i].IsActive() {
			ts := leftAt.UTC()
			out[i].LeftAt = &ts
		}
	}
	return out
}

// SetMyGroupNickname sets or clears the actor's nickname in a group (visible to all members).
func (s *Service) SetMyGroupNickname(ctx context.Context, in SetGroupNicknameInput) (*GroupResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	nickname, err := normalizeGroupNickname(in.Nickname)
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv == nil || conv.Type != model.ConversationTypeGroup {
		return nil, ErrConversationNotFound
	}
	if !conv.IsActiveMember(in.ActorID) {
		return nil, ErrForbidden
	}

	updated, err := s.chat.SetGroupMemberNickname(ctx, conversationID, in.ActorID, nickname)
	if err != nil {
		if errorsIsConversationNotFound(err) {
			return nil, ErrForbidden
		}
		return nil, err
	}
	return s.buildGroupResponse(ctx, updated, in.ActorID)
}

func normalizeGroupNickname(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > model.MaxGroupNicknameLength {
		return "", fmt.Errorf("%w: nickname must be at most %d characters", ErrInvalidInput, model.MaxGroupNicknameLength)
	}
	return trimmed, nil
}

// buildGroupResponse builds a group payload and attaches member profile fields.
func (s *Service) buildGroupResponse(ctx context.Context, conv *model.Conversation, viewerID bson.ObjectID) (*GroupResponse, error) {
	resp := toGroupResponse(conv, viewerID)
	if resp == nil {
		return nil, nil
	}
	if s == nil || s.users == nil || conv == nil || len(conv.Members) == 0 {
		return resp, nil
	}

	ids := make([]bson.ObjectID, 0, len(conv.Members))
	for _, m := range conv.Members {
		ids = append(ids, m.UserID)
	}
	usersByID, err := s.usersByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	onlineByUser := s.onlineByIDs(ctx, ids)

	for i := range resp.Members {
		uid := resp.Members[i].UserID
		user := usersByID[uid]
		if user != nil {
			resp.Members[i].Username = optionalString(user.Username)
			// Prefer group nickname for display when set (visible to all members).
			if resp.Members[i].Nickname != nil && *resp.Members[i].Nickname != "" {
				resp.Members[i].DisplayName = resp.Members[i].Nickname
			} else {
				resp.Members[i].DisplayName = optionalString(user.DisplayName)
			}
			resp.Members[i].ProfileImage = optionalString(user.ProfileImage)
			if !onlineByUser[uid] {
				resp.Members[i].LastSeenAt = user.LastSeenAt
			}
		} else if resp.Members[i].Nickname != nil && *resp.Members[i].Nickname != "" {
			resp.Members[i].DisplayName = resp.Members[i].Nickname
		}
		resp.Members[i].Online = onlineByUser[uid]
	}
	return resp, nil
}

func toGroupResponse(conv *model.Conversation, viewerID bson.ObjectID) *GroupResponse {
	if conv == nil {
		return nil
	}
	members := make([]GroupMemberResponse, 0, len(conv.Members))
	for _, m := range conv.Members {
		item := GroupMemberResponse{
			UserID:   m.UserID.Hex(),
			Role:     m.Role,
			JoinedAt: m.JoinedAt,
			LeftAt:   m.LeftAt,
		}
		if m.Nickname != "" {
			item.Nickname = optionalString(m.Nickname)
		}
		members = append(members, item)
	}
	participants := make([]string, 0, len(conv.Participants))
	for _, id := range conv.Participants {
		participants = append(participants, id.Hex())
	}
	canMessage := conv.IsActive() && conv.IsActiveMember(viewerID)
	resp := &GroupResponse{
		ID:            conv.ID.Hex(),
		Type:          conv.Type,
		Name:          conv.Name,
		Description:   conv.Description,
		ImageMediaID:  mediaIDString(conv.ImageMediaID),
		CreatedBy:     conv.CreatedBy.Hex(),
		Members:       members,
		Participants:  participants,
		MyRole:        conv.MemberRole(viewerID),
		CanMessage:    canMessage,
		Active:        conv.IsActive(),
		CreatedAt:     conv.CreatedAt,
		UpdatedAt:     conv.UpdatedAt,
		LastMessageAt: conv.LastMessageAt,
	}
	if resp.ImageMediaID != nil {
		resp.ImageURL = mediaURLString(*resp.ImageMediaID)
	}
	return resp
}

func errorsIsConversationNotFound(err error) bool {
	return errors.Is(err, chatrepo.ErrConversationNotFound)
}
