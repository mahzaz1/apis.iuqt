package handler

import (
	"context"

	"apis.iuqt/internal/modules/live/notify"
	appws "apis.iuqt/internal/websocket"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// DeliveryMarker returns the adapter used by JPush 送达 confirmation.
func (h *Handler) DeliveryMarker() notify.MessageDeliveryMarker {
	return deliveryMarker{h: h}
}

// deliveryMarker adapts chat service Mark*Delivered into notify.MessageDeliveryMarker.
type deliveryMarker struct {
	h *Handler
}

func (m deliveryMarker) ConfirmPrivateDelivered(ctx context.Context, messageID string) (*notify.DeliveredNotify, error) {
	if m.h == nil || m.h.service == nil {
		return nil, nil
	}
	r, err := m.h.service.MarkMessageDelivered(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if r == nil || !r.Changed {
		return &notify.DeliveredNotify{Changed: false}, nil
	}
	if m.h.delivery != nil {
		if mid, err := bson.ObjectIDFromHex(r.MessageID); err == nil {
			rid, _ := bson.ObjectIDFromHex(r.UserID)
			m.h.delivery.CancelFallback(mid, rid)
		}
	}
	return &notify.DeliveredNotify{
		ConversationID: r.ConversationID,
		MessageID:      r.MessageID,
		DeliveredAt:    r.DeliveredAt,
		UserID:         r.UserID,
		SenderID:       r.SenderID,
		Changed:        true,
	}, nil
}

func (m deliveryMarker) ConfirmGroupDelivered(ctx context.Context, messageID string, recipientID bson.ObjectID) (*notify.DeliveredNotify, error) {
	if m.h == nil || m.h.service == nil {
		return nil, nil
	}
	r, err := m.h.service.MarkGroupMessageDelivered(ctx, messageID, recipientID)
	if err != nil {
		return nil, err
	}
	if r == nil || !r.Changed {
		return &notify.DeliveredNotify{Changed: false}, nil
	}
	if m.h.delivery != nil {
		if mid, err := bson.ObjectIDFromHex(r.MessageID); err == nil {
			m.h.delivery.CancelFallback(mid, recipientID)
		}
	}
	return &notify.DeliveredNotify{
		ConversationID: r.ConversationID,
		MessageID:      r.MessageID,
		DeliveredAt:    r.DeliveredAt,
		UserID:         r.UserID,
		SenderID:       r.SenderID,
		Changed:        true,
	}, nil
}

// NotifyMessageDelivered implements notify.DeliveryNotifier.
func (h *Handler) NotifyMessageDelivered(n notify.DeliveredNotify) {
	if h == nil || h.hub == nil || !n.Changed || n.MessageID == "" {
		return
	}
	data := map[string]any{
		"conversation_id": n.ConversationID,
		"message_id":      n.MessageID,
		"delivered_at":    n.DeliveredAt,
	}
	if n.UserID != "" {
		data["user_id"] = n.UserID
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageDelivered, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if oid, err := bson.ObjectIDFromHex(n.SenderID); err == nil {
		_ = h.hub.SendToUser(oid, payload)
	}
}
