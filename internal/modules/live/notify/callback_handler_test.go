package notify

import "testing"

func TestExtractCallbackIDs(t *testing.T) {
	t.Parallel()
	mid, uid, jp := extractCallbackIDs([]byte(`{"params":{"message_id":"abc","user_id":"u1","msg_id":"99"}}`))
	if mid != "abc" || uid != "u1" || jp != "99" {
		t.Fatalf("got mid=%q uid=%q jp=%q", mid, uid, jp)
	}
	mid, uid, jp = extractCallbackIDs([]byte(`{"callback":{"params":{"message_id":"m2","user_id":"u2"}}}`))
	if mid != "m2" || uid != "u2" {
		t.Fatalf("nested got mid=%q uid=%q jp=%q", mid, uid, jp)
	}
}

func TestParseCallbackEvidenceExactFields(t *testing.T) {
	t.Parallel()
	raw := []byte(`{
		"msg_id": 18103789940771480,
		"type": 1,
		"status": 0,
		"registration_id": "rid-1",
		"params": {
			"message_id": "aaaaaaaaaaaaaaaaaaaaaaaa",
			"user_id": "bbbbbbbbbbbbbbbbbbbbbbbb",
			"type": "new_message"
		}
	}`)
	ev := parseCallbackEvidence(raw)
	if ev.MessageID != "aaaaaaaaaaaaaaaaaaaaaaaa" || ev.UserID != "bbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("ids=%q/%q", ev.MessageID, ev.UserID)
	}
	if ev.JPushMsgID != "18103789940771480" {
		t.Fatalf("msg_id=%q", ev.JPushMsgID)
	}
	if ev.CallbackType != 1 || ev.Status == nil || *ev.Status != 0 {
		t.Fatalf("type=%d status=%v", ev.CallbackType, ev.Status)
	}
	if len(ev.RegistrationIDs) != 1 || ev.RegistrationIDs[0] != "rid-1" {
		t.Fatalf("rids=%v", ev.RegistrationIDs)
	}
	if !ev.looksDelivered() {
		t.Fatal("expected delivered hint")
	}
}

func TestParseCallbackEvidenceRegistrationIDsArray(t *testing.T) {
	t.Parallel()
	ev := parseCallbackEvidence([]byte(`{"msg_id":"42","registration_ids":["a","b"],"params":{"message_id":"m"}}`))
	if ev.JPushMsgID != "42" || len(ev.RegistrationIDs) != 2 {
		t.Fatalf("got jp=%q rids=%v", ev.JPushMsgID, ev.RegistrationIDs)
	}
}

func TestQueryRegistrationDeliveryHelpers(t *testing.T) {
	t.Parallel()
	if jpushMsgIDString(float64(42)) != "42" {
		t.Fatal("float msg id")
	}
	if jpushMsgIDString(nil) != "" {
		t.Fatal("nil msg id")
	}
}
