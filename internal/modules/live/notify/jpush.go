package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	jpushPushURL     = "https://api.jpush.cn/v3/push"
	jpushMaxAudience = 1000
)

// JPushConfig holds Jiguang / JPush server credentials.
type JPushConfig struct {
	AppKey       string
	MasterSecret string
	// APIBase overrides the push host (tests). Empty uses https://api.jpush.cn.
	APIBase string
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
	if p == nil || len(userIDs) == 0 || p.tokens == nil {
		return nil
	}
	items, err := p.tokens.ListTokensByUsers(ctx, userIDs)
	if err != nil {
		log.Printf("jpush list tokens failed: %v", err)
		return nil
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
		return nil
	}

	for start := 0; start < len(ids); start += jpushMaxAudience {
		end := start + jpushMaxAudience
		if end > len(ids) {
			end = len(ids)
		}
		if err := p.pushBatch(ctx, ids[start:end], payload); err != nil {
			log.Printf("jpush push failed: %v", err)
		}
	}
	return nil
}

func (p *JPushPush) pushBatch(ctx context.Context, registrationIDs []string, payload PushPayload) error {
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
				"alert":  alert,
				"title":  title,
				"extras": extras,
			},
			"ios": map[string]any{
				"alert":  alert,
				"extras": extras,
				"sound":  "default",
			},
		},
		"message": map[string]any{
			"msg_content": alert,
			"title":       title,
			"content_type": "text",
			"extras":      extras,
		},
		"options": map[string]any{
			"apns_production": false,
			"time_to_live":    86400,
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}

	url := strings.TrimRight(p.cfg.APIBase, "/")
	if url == "" {
		url = jpushPushURL
	} else if !strings.HasSuffix(url, "/v3/push") {
		url = url + "/v3/push"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(strings.TrimSpace(p.cfg.AppKey), strings.TrimSpace(p.cfg.MasterSecret))

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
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
	return fmt.Errorf("jpush status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
}

