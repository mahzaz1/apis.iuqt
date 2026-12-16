package notify

import "testing"

func TestAlertTitleBodyMessageAndSocial(t *testing.T) {
	t.Parallel()

	title, alert := AlertTitleBody(PushPayload{
		Type:       TypeNewMessage,
		SenderName: "Ali",
		Preview:    "hello",
	})
	if title != "Ali" || alert != "hello" {
		t.Fatalf("private message: title=%q alert=%q", title, alert)
	}

	title, alert = AlertTitleBody(PushPayload{
		Type:       TypeNewMessage,
		SenderName: "Ali",
		GroupName:  "Family",
		Preview:    "hi",
	})
	if title != "Family" || alert != "Ali: hi" {
		t.Fatalf("group message: title=%q alert=%q", title, alert)
	}

	title, alert = AlertTitleBody(PushPayload{Type: TypeFriendRequest, UserName: "Sara"})
	if title != "Friend request" || alert != "Sara sent you a friend request" {
		t.Fatalf("friend request: title=%q alert=%q", title, alert)
	}

	title, alert = AlertTitleBody(PushPayload{Type: TypeFriendAccepted, UserName: "Sara"})
	if title != "Friend request" || alert != "Sara accepted your friend request" {
		t.Fatalf("friend accepted: title=%q alert=%q", title, alert)
	}

	title, alert = AlertTitleBody(PushPayload{Type: TypeGroupAdded, GroupName: "Family"})
	if title != "Group" || alert != "You were added to Family" {
		t.Fatalf("group added: title=%q alert=%q", title, alert)
	}

	title, alert = AlertTitleBody(PushPayload{Type: TypeSessionReplaced})
	if title != "Security" || alert != "Signed in on another device" {
		t.Fatalf("session: title=%q alert=%q", title, alert)
	}
}

func TestMessagePreviewText(t *testing.T) {
	t.Parallel()
	if got := MessagePreviewText("image", "x", ""); got != "Photo" {
		t.Fatalf("image=%q", got)
	}
	if got := MessagePreviewText("document", "", "cv.pdf"); got != "cv.pdf" {
		t.Fatalf("document=%q", got)
	}
	if got := MessagePreviewText("text", "  hello  ", ""); got != "hello" {
		t.Fatalf("text=%q", got)
	}
}
