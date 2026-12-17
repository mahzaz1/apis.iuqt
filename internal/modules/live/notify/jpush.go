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
	// Required when true: missing credentials is a hard configuration error (B1).
	Required bool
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

// MaskedAppKey returns a safe log fragment of the AppKey.
func (c JPushConfig) MaskedAppKey() string {
	k := strings.TrimSpace(c.AppKey)
	if len(k) <= 8 {
		if k == "" {
			return "(missing)"
		}
		return k[:2] + "…"
	}
	return k[:4] + "…" + k[len(k)-4:]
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

// SendToUsersWithReceipt pushes and returns per-batch provider msg_ids + RIDs.
func (p *JPushPush) SendToUsersWithReceipt(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) (*PushReceipt, error) {
	if p == nil || len(userIDs) == 0 || p.tokens == nil {
		return &PushReceipt{Outcome: PushOutcomeNoTarget}, nil
	}
	items, err := p.tokens.ListTokensByUsers(ctx, userIDs)
	if err != nil {
		log.Printf("jpush list tokens failed: %v", err)
		return &PushReceipt{Outcome: PushOutcomeLookupErr}, fmt.Errorf("jpush list tokens: %w", err)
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
		return &PushReceipt{Outcome: PushOutcomeNoTarget}, nil
	}

	out := &PushReceipt{
		RegistrationIDs: ids,
		Batches:         make([]PushBatchReceipt, 0, (len(ids)+jpushMaxAudience-1)/jpushMaxAudience),
	}
	var accepted, failed int
	for start := 0; start < len(ids); start += jpushMaxAudience {
		end := start + jpushMaxAudience
		if end > len(ids) {
			end = len(ids)
		}
		batchIDs := ids[start:end]
		msgID, err := p.pushBatch(ctx, batchIDs, payload)
		if err != nil {
			log.Printf("jpush push failed: %v", err)
			failed++
			continue
		}
		if msgID == "" {
			failed++
			continue
		}
		accepted++
		out.Batches = append(out.Batches, PushBatchReceipt{
			MsgID:           msgID,
			RegistrationIDs: append([]string(nil), batchIDs...),
		})
		if out.MsgID == "" {
			out.MsgID = msgID
		}
	}
	switch {
	case accepted == 0:
		out.Outcome = PushOutcomeFailed
		return out, fmt.Errorf("jpush: all batches failed")
	case failed > 0:
		out.Outcome = PushOutcomePartial
		return out, nil
	default:
		out.Outcome = PushOutcomeAccepted
		return out, nil
	}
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
		return parseJPushMsgID(respBody), nil
	}

	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(respBody, &errBody)
	// 1011 = no valid target in audience — do NOT mass-delete stored RIDs (B2).
	if errBody.Error.Code == 1011 {
		log.Printf("jpush 1011 no eligible target (batch_size=%d); leaving stored registration_ids untouched", len(registrationIDs))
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
			return parseJPushMsgID(respBody2), nil
		}
		return "", fmt.Errorf("jpush status=%d body=%s", resp2.StatusCode, strings.TrimSpace(string(respBody2)))
	}
	return "", fmt.Errorf("jpush status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
}

func parseJPushMsgID(raw []byte) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var okBody struct {
		MsgID any `json:"msg_id"`
	}
	if err := dec.Decode(&okBody); err != nil {
		return ""
	}
	return jpushMsgIDString(okBody.MsgID)
}

func jpushMsgIDString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		// Prefer UseNumber path; keep integer formatting if float slips through.
		return strconv.FormatInt(int64(t), 10)
	default:
		s := strings.TrimSpace(fmt.Sprint(t))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

// QueryRegistrationDelivery returns true if any requested registration_id has
// explicit status 0 (送达) for this provider msg_id.
func (p *JPushPush) QueryRegistrationDelivery(ctx context.Context, msgID string, registrationIDs []string) (bool, error) {
	if p == nil || strings.TrimSpace(msgID) == "" || len(registrationIDs) == 0 {
		return false, nil
	}
	wanted := map[string]struct{}{}
	for _, id := range registrationIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			wanted[id] = struct{}{}
		}
	}
	if len(wanted) == 0 {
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
	dec := json.NewDecoder(bytes.NewReader(respBody))
	dec.UseNumber()
	var parsed map[string]struct {
		Status *int `json:"status"`
	}
	if err := dec.Decode(&parsed); err != nil {
		return false, err
	}
	for rid, st := range parsed {
		if _, ok := wanted[rid]; !ok {
			continue
		}
		if st.Status == nil {
			continue // absent/null is not delivered
		}
		if *st.Status == jpushDeliveredCode {
			return true, nil
		}
	}
	return false, nil
}
