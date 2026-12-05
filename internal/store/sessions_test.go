package store

import (
	"context"
	"errors"
	"testing"
)

func TestSessionSummary(t *testing.T) {
	st, userID := newTestStore(t)
	ctx := context.Background()

	sess, err := st.CreateSession(ctx, userID, "cli")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if sess.SummaryCutoffID != 0 {
		t.Fatalf("new session cutoff = %d, want 0", sess.SummaryCutoffID)
	}

	var ids []int64
	for _, content := range []string{"one", "two", "three"} {
		id, err := st.AppendMessage(ctx, Message{SessionID: sess.ID, Role: "user", Content: content})
		if err != nil {
			t.Fatalf("append %s: %v", content, err)
		}
		ids = append(ids, id)
	}

	if err := st.UpdateSessionSummary(ctx, sess.ID, "summary", ids[1]); err != nil {
		t.Fatalf("UpdateSessionSummary: %v", err)
	}
	latest, err := st.FindLatestSession(ctx, userID, "cli")
	if err != nil {
		t.Fatalf("FindLatestSession: %v", err)
	}
	if latest.Summary != "summary" || latest.SummaryCutoffID != ids[1] {
		t.Fatalf("session = summary %q cutoff %d, want %q cutoff %d",
			latest.Summary, latest.SummaryCutoffID, "summary", ids[1])
	}

	after, err := st.ListMessagesAfter(ctx, sess.ID, latest.SummaryCutoffID)
	if err != nil {
		t.Fatalf("ListMessagesAfter: %v", err)
	}
	if len(after) != 1 || after[0].ID != ids[2] {
		t.Fatalf("messages after cutoff = %+v, want only %d", after, ids[2])
	}

	missing := "00000000-0000-0000-0000-000000000000"
	if err := st.UpdateSessionSummary(ctx, missing, "summary", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateSessionSummary for missing session = %v, want ErrNotFound", err)
	}
}
