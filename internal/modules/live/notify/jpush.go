package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	jpushPushURL       = "https://api.jpush.cn/v3/push"
	jpushReportStatus  = "https://report.jpush.cn/v3/status/message"
	jpushMaxAudience   = 1000
	jpushDeliveredCode = 0 // registration_id status: 0 = 送达 (reached device)
)

// JPushConfig holds Jiguang / JPush server credentials.
type JPushConfig struct {
	AppKey       string
	MasterSecret string
	// APNsProduction selects iOS APNs production (true) vs sandbox (false).
	APNsProduction bool
	// CallbackURL optional VIP delivery callback (must be allowlisted in JPush console).
	CallbackURL string
	// APIBase overrides the push host (tests). Empty uses https://api.jpush.cn.
	APIBase string
	// ReportBase overrides report host (tests). Empty uses https://report.jpush.cn.
	ReportBase string
	// HTTPClient optional; defaults to a short-timeout client.
	HTTPClient *http.Client
}

// Configured reports whether AppKey and Master Secret are set.
func (c JPushConfig) Configured() bool {
	return strings.TrimSpace(c.AppKey) != "" && strings.TrimSpace(c.MasterSecret) != ""
}

// JPushPush sends notifications via JPush REST API v3 (registration_id audience).
// Device tokens stored by POST /api/v1/devices must be JPush registration IDs.
type JPushPush struct {
	cfg    JPushConfig
	tokens DeviceTokenSource
	client *http.Client
}

// NewJPushPush builds a JPush sender.
func NewJPushPush(cfg JPushConfig, tokens DeviceTokenSource) (*JPushPush, error) {
	if !cfg.Configured() {
		return nil, fmt.Errorf("JPUSH_APP_KEY and JPUSH_MASTER_SECRET are required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &JPushPush{cfg: cfg, tokens: tokens, client: client}, nil
}

// SendToUsers pushes to all registered JPush registration IDs for the users.
// Delivery failures are logged and do not fail the call lifecycle.
func (p *JPushPush) SendToUsers(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) error {
	_, err := p.SendToUsersWithReceipt(ctx, userIDs, payload)
	return err
}

// SendToUsersWithReceipt pushes and returns the JPush msg_id + registration IDs used.
func (p *JPushPush) SendToUsersWithReceipt(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) (*PushReceipt, error) {
	if p == nil || len(userIDs) == 0 || p.tokens == nil {
		return nil, nil
	}
	items, err := p.tokens.ListTokensByUsers(ctx, userIDs)
	if err != nil {
		log.Printf("jpush list tokens failed: %v", err)
		return nil, nil
	}
	ids := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		id := strings.TrimSpace(item.Token)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	out := &PushReceipt{RegistrationIDs: ids}
	for start := 0; start < len(ids); start += jpushMaxAudience {
		end := start + jpushMaxAudience
		if end > len(ids) {
			end = len(ids)
		}
		msgID, err := p.pushBatch(ctx, ids[start:end], payload)
		if err != nil {
			log.Printf("jpush push failed: %v", err)
			continue
		}
		if msgID != "" {
			out.MsgID = msgID
		}
	}
	if out.MsgID == "" {
		return out, nil
	}
	return out, nil
}

func (p *JPushPush) pushBatch(ctx context.Context, registrationIDs []string, payload PushPayload) (string, error) {
	title, alert := AlertTitleBody(payload)
	extras := payloadToData(payload)
	body := map[string]any{
		"platform": "all",
		"audience": map[string]any{
			"registration_id": registrationIDs,
		},
		"notification": map[string]any{
			"alert": alert,
			"android": map[string]any{
				"alert":    alert,
				"title":    title,
				"extras":   extras,
				"priority": 2, // high — better chance when app is background/killed
			},
			"ios": map[string]any{
				"alert":  alert,
				"extras": extras,
				"sound":  "default",
			},
		},
		"message": map[string]any{
			"msg_content":  alert,
			"title":        title,
			"content_type": "text",
			"extras":       extras,
		},
		"options": map[string]any{
			"apns_production": p.cfg.APNsProduction,
			"time_to_live":    86400,
		},
	}
	if cb := strings.TrimSpace(p.cfg.CallbackURL); cb != "" && payload.Type == TypeNewMessage {
		body["callback"] = map[string]any{
			"url": cb,
			"params": map[string]string{
				"type":            payload.Type,
				"message_id":      payload.MessageID,
				"conversation_id": payload.ConversationID,
				"user_id":         payload.UserID,
			},
			"type": 1, // 送达回执
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	url := strings.TrimRight(p.cfg.APIBase, "/")
	if url == "" {
		url = jpushPushURL
	} else if !strings.HasSuffix(url, "/v3/push") {
		url = url + "/v3/push"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(strings.TrimSpace(p.cfg.AppKey), strings.TrimSpace(p.cfg.MasterSecret))

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var okBody struct {
			MsgID any `json:"msg_id"`
		}
		_ = json.Unmarshal(respBody, &okBody)
		return jpushMsgIDString(okBody.MsgID), nil
	}

	// Drop obviously invalid registration IDs when JPush reports them.
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(respBody, &errBody)
	if errBody.Error.Code == 1011 || strings.Contains(strings.ToLower(errBody.Error.Message), "registration") {
		for _, id := range registrationIDs {
			if delErr := p.tokens.DeleteByToken(ctx, id); delErr != nil {
				log.Printf("jpush delete invalid registration_id failed: %v", delErr)
			}
		}
	}
	// Callback URL not allowlisted — retry once without callback.
	if errBody.Error.Code == 1018 && body["callback"] != nil {
		delete(body, "callback")
		raw2, mErr := json.Marshal(body)
		if mErr != nil {
			return "", mErr
		}
		req2, rErr := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw2))
		if rErr != nil {
			return "", rErr
		}
		req2.Header.Set("Content-Type", "application/json")
		req2.SetBasicAuth(strings.TrimSpace(p.cfg.AppKey), strings.TrimSpace(p.cfg.MasterSecret))
		resp2, dErr := p.client.Do(req2)
		if dErr != nil {
			return "", dErr
		}
		defer resp2.Body.Close()
		respBody2, _ := io.ReadAll(io.LimitReader(resp2.Body, 64<<10))
		if resp2.StatusCode >= 200 && resp2.StatusCode < 300 {
			var okBody struct {
				MsgID any `json:"msg_id"`
			}
			_ = json.Unmarshal(respBody2, &okBody)
			return jpushMsgIDString(okBody.MsgID), nil
		}
		return "", fmt.Errorf("jpush status=%d body=%s", resp2.StatusCode, strings.TrimSpace(string(respBody2)))
	}
	return "", fmt.Errorf("jpush status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
}

func jpushMsgIDString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		s := strings.TrimSpace(fmt.Sprint(t))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

// QueryRegistrationDelivery returns true if any registration_id has status 0 (送达).
func (p *JPushPush) QueryRegistrationDelivery(ctx context.Context, msgID string, registrationIDs []string) (bool, error) {
	if p == nil || strings.TrimSpace(msgID) == "" || len(registrationIDs) == 0 {
		return false, nil
	}
	base := strings.TrimRight(p.cfg.ReportBase, "/")
	if base == "" {
		base = "https://report.jpush.cn"
	}
	url := base + "/v3/status/message"
	raw, err := json.Marshal(map[string]any{
		"msg_id":           msgID,
		"registration_ids": registrationIDs,
	})
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(strings.TrimSpace(p.cfg.AppKey), strings.TrimSpace(p.cfg.MasterSecret))
	resp, err := p.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("jpush status query status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var parsed map[string]struct {
		Status int `json:"status"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return false, err
	}
	for _, st := range parsed {
		if st.Status == jpushDeliveredCode {
			return true, nil
		}
	}
	return false, nil
}
