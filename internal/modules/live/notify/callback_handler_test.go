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

func TestQueryRegistrationDeliveryHelpers(t *testing.T) {
	t.Parallel()
	if jpushMsgIDString(float64(42)) != "42" {
		t.Fatal("float msg id")
	}
	if jpushMsgIDString(nil) != "" {
		t.Fatal("nil msg id")
	}
}
