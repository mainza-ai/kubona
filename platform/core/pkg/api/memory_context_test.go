package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/memory"
	"github.com/mainza-ai/kubona/core/pkg/session"
)

func TestRecallContextForTurnInjectsBoundedMemory(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "ctx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	sm := session.NewManager(l)
	sess, err := sm.CreateSession("ctx", 1, "default")
	if err != nil {
		t.Fatal(err)
	}
	store := memory.NewPersistentHindsightStore(l.DB())
	s := &Server{sessionMgr: sm, memoryStore: store}
	text := "the alpha campaign used ZNE with three scale factors"
	store.RetainScoped("default", "default", memory.BankExperiences, text, 0.9, nil)

	out := s.recallContextForTurn(sess.ID, text)
	if len(out) != 1 || out[0].Role != "user" {
		t.Fatalf("recall context=%+v want one cache-safe user context message", out)
	}
	if !strings.Contains(out[0].Content, "alpha campaign") || !strings.Contains(out[0].Content, "[RECALLED_LAB_MEMORY") {
		t.Fatalf("memory missing or unframed in context: %q", out[0].Content)
	}
	baseHistory := []llm.ChatMessage{
		{Role: "system", Content: "sys-charter\nCONSTRAINTS:\n- never fabricate"},
		{Role: "user", Content: "turn 1"},
		{Role: "assistant", Content: "reply 1"},
		{Role: "user", Content: "turn 2"},
	}
	merged1 := withRecalledMemory(baseHistory, out)
	if len(merged1) != 5 {
		t.Fatalf("merge len=%d want 5: %+v", len(merged1), merged1)
	}
	// Cache-stability invariant: system prompt and all prior turns before the
	// trailing user turn remain byte-identical even when recalled memory changes.
	merged2 := withRecalledMemory(baseHistory, []llm.ChatMessage{{Role: "user", Content: "[RECALLED_LAB_MEMORY]\ndifferent turn recall\n[/RECALLED_LAB_MEMORY]"}})
	for i := 0; i < 3; i++ {
		if merged1[i].Role != merged2[i].Role || merged1[i].Content != merged2[i].Content {
			t.Fatalf("prefix cache invalidated at index %d: %+v vs %+v", i, merged1[i], merged2[i])
		}
	}
	if merged1[3].Content != out[0].Content || merged1[4].Content != "turn 2" {
		t.Fatalf("recalled memory must precede trailing user turn: %+v", merged1)
	}

	t.Setenv("KUBONA_AUTO_RECALL", "0")
	if got := s.recallContextForTurn(sess.ID, text); len(got) != 0 {
		t.Fatalf("auto recall opt-out ignored: %+v", got)
	}
}
