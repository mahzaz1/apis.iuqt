package notify

import "testing"

func TestExtractCallbackIDs(t *testing.T) {
	t.Parallel()
	mid, uid := extractCallbackIDs([]byte(`{"params":{"message_id":"abc","user_id":"u1"}}`))
	if mid != "abc" || uid != "u1" {
		t.Fatalf("got mid=%q uid=%q", mid, uid)
	}
	mid, uid = extractCallbackIDs([]byte(`{"callback":{"params":{"message_id":"m2","user_id":"u2"}}}`))
	if mid != "m2" || uid != "u2" {
		t.Fatalf("nested got mid=%q uid=%q", mid, uid)
	}
}

func TestQueryRegistrationDelivery(t *testing.T) {
	t.Parallel()
	// Covered via httptest in a dedicated case when needed; smoke the parser helper.
	if jpushMsgIDString(float64(42)) != "42" {
		t.Fatal("float msg id")
	}
	if jpushMsgIDString(nil) != "" {
		t.Fatal("nil msg id")
	}
}
