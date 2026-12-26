package pdftext

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/joalavedra/handoff/internal/testutil"
)

func show(s string) string { return "BT /F1 12 Tf 72 720 Td (" + s + ") Tj ET" }

func TestExtract(t *testing.T) {
	ctx := context.Background()
	text, more, err := Extract(ctx, testutil.PDF(show("Rent is due"), show("on the first")), 1000)
	if err != nil || more || !strings.Contains(text, "Rent is due") || !strings.Contains(text, "on the first") {
		t.Fatalf("%q %v %v", text, more, err)
	}
	if text, more, err = Extract(ctx, testutil.PDF(show("Rent is due")), 4); err != nil || !more || text != "Rent" {
		t.Fatalf("clipped: %q %v %v", text, more, err)
	}
	if text, _, err = Extract(ctx, testutil.PDF(""), 1000); err != nil || strings.TrimSpace(text) != "" {
		t.Fatalf("a page without text: %q %v", text, err)
	}
	for name, data := range map[string][]byte{"empty": nil, "not a pdf": []byte("hello"), "cut short": testutil.PDF(show("x"))[:200]} {
		if _, _, err := Extract(ctx, data, 1000); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A small file that unpacks into far more than it should is stopped, soon, and the server carries on.
func TestExtractBounds(t *testing.T) {
	bomb := testutil.PDF("BT /F1 12 Tf (" + strings.Repeat("A", 1<<30/2) + ") Tj ET")
	if len(bomb) > 10<<20 {
		t.Fatalf("the test file is %d bytes", len(bomb))
	}
	start := time.Now()
	text, _, err := Extract(context.Background(), bomb, 1000)
	if took := time.Since(start); took > timeLimit+3*time.Second {
		t.Fatalf("took %s", took)
	}
	if err == nil && len(text) > 1000 {
		t.Fatalf("%d bytes came back", len(text))
	}
	t.Logf("bomb: %v in %s", err, time.Since(start))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Extract(ctx, testutil.PDF(show("x")), 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}
