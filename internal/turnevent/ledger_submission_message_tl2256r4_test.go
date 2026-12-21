package turnevent

import (
	"testing"

	"reasonix/internal/event"
)

func TestSubmissionMessageMappingRoundTrip(t *testing.T) {
	path := testSessionPath(t)
	l := openTestLedger(t, path, "session")
	l.SetRoutingMetadata("epoch-r4", "submission-r4-1")
	l.RecordMessageIDForPendingSubmission("01JZR4MSGAAAAAAAAAAAAAAAAAA")
	turnID, err := l.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if turnID == "" {
		t.Fatal("empty turn id")
	}
	if got := l.MessageIDForSubmission("submission-r4-1"); got != "01JZR4MSGAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("MessageIDForSubmission = %q, want the minted id", got)
	}
	l2 := openTestLedger(t, testSessionPath(t), "session2")
	l2.RecordMessageIDForPendingSubmission("01JZR4MSGBBBBBBBBBBBBBBBBBBBB")
	if _, err := l2.Begin(); err != nil {
		t.Fatalf("Begin l2: %v", err)
	}
	if got := l2.MessageIDForSubmission(""); got != "" {
		t.Fatalf("empty submission resolved an id %q; want empty", got)
	}
}

func TestSubmissionMessageMappingSurvivesRestart(t *testing.T) {
	path := testSessionPath(t)
	{
		l := openTestLedger(t, path, "session")
		l.SetRoutingMetadata("epoch-r4", "submission-r4-2")
		l.RecordMessageIDForPendingSubmission("01JZR4MSGCCCCCCCCCCCCCCCCCCCC")
		if _, err := l.Begin(); err != nil {
			t.Fatalf("Begin: %v", err)
		}
		if _, ok, err := l.Append(event.Event{Kind: event.TurnStarted, UserMessage: &event.TurnUserMessage{ID: "01JZR4MSGCCCCCCCCCCCCCCCCCCCC", Role: "user", Content: "直接发的问题"}}, event.TurnInProgress); err != nil || !ok {
			t.Fatalf("append admission frame: ok=%v err=%v", ok, err)
		}
		if err := l.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	l := openTestLedger(t, path, "session")
	if got := l.MessageIDForSubmission("submission-r4-2"); got != "01JZR4MSGCCCCCCCCCCCCCCCCCCCC" {
		t.Fatalf("mapping after restart = %q, want rebuilt from the persisted admission frame", got)
	}
}
