package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListCountries(t *testing.T) {
	t.Parallel()
	h := New()
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/countries", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type=%q", ct)
	}

	var items []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(items) < 50 {
		t.Fatalf("expected many countries, got %d", len(items))
	}

	var foundPK bool
	for _, item := range items {
		if item["country_code"] == "PK" {
			foundPK = true
			if item["phone_code"] != "+92" {
				t.Fatalf("PK phone_code=%v", item["phone_code"])
			}
			if item["country_name"] != "Pakistan" {
				t.Fatalf("PK country_name=%v", item["country_name"])
			}
			if item["flag"] == nil || item["flag"] == "" {
				t.Fatal("PK flag missing")
			}
			break
		}
	}
	if !foundPK {
		t.Fatal("Pakistan missing from countries list")
	}
}
