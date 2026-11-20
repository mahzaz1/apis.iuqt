package model

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestOrderedUserPair(t *testing.T) {
	t.Parallel()

	low := bson.ObjectID{0x01}
	high := bson.ObjectID{0x02}

	gotLow, gotHigh := OrderedUserPair(high, low)
	if gotLow != low || gotHigh != high {
		t.Fatalf("got %v/%v, want %v/%v", gotLow, gotHigh, low, high)
	}
}
