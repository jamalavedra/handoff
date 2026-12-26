package core_test

import (
	"strings"
	"testing"

	"github.com/joalavedra/handoff/internal/core"
)

// The built-in agent sees a task's files with the task and reads the text ones, but only what the
// person asking can see.
func TestAssistantReadsAttachments(t *testing.T) {
	replies := make([]map[string]any, 5)
	srv, reqs := scriptedModel(t, replies...)
	e, admin, _ := assistantEnv(t, srv, "asstfiles")
	bob := e.person(t, admin, "Bob")
	e.project(t, admin, "Board", "private")
	attach := func(nt core.NewTask, text string) (task, file string) {
		task = e.create(t, admin, nt)[0].ID
		waitTriage(t, e, admin, task)
		f, err := e.s.AddAttachment(e.ctx, admin, core.Upload{FileParent: core.FileParent{Task: task}, Name: "contract.txt", Data: []byte(text)})
		if err != nil {
			t.Fatal(err)
		}
		return task, f.ID
	}
	open, contract := attach(core.NewTask{Title: "Review the contract"}, "Notice period: 60 days. "+strings.Repeat("x", 7000)+"THE END")
	_, secret := attach(core.NewTask{Title: "Board pay", Project: "Board"}, "salary figures")

	replies[0] = calls(toolCall("1", "get_task", map[string]any{"id": open}))
	replies[1] = calls(toolCall("2", "read_attachment", map[string]any{"id": contract}))
	replies[2] = calls(toolCall("3", "read_attachment", map[string]any{"id": contract, "from": 6000}))
	replies[3] = calls(toolCall("4", "read_attachment", map[string]any{"id": secret}))
	replies[4] = say("60 days")
	if _, err := e.s.AssistantChat(e.ctx, bob, ask("What notice does the contract give?")); err != nil {
		t.Fatal(err)
	}
	if first := asJSON(reqs()[2].Messages); !strings.Contains(first, `next\":6000`) || strings.Contains(first, "THE END") {
		t.Fatal("the first part isn't the first 6000 bytes")
	}
	seen := asJSON(reqs()[4].Messages)
	for _, want := range []string{"contract.txt", contract, "Notice period: 60 days.", "THE END"} {
		if !strings.Contains(seen, want) {
			t.Fatalf("the model never got %q", want)
		}
	}
	if strings.Contains(seen, "salary figures") {
		t.Fatal("the agent read a file the person can't see")
	}
}
