package mailer

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func capture() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func TestLogLogsTheLinkButNotTheRecipient(t *testing.T) {
	log, buf := capture()
	if err := New("log", log).SendPasswordReset(context.Background(), "who@example.test", "http://x/reset?token=abc"); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "http://x/reset?token=abc") || !strings.Contains(out, "level=INFO") {
		t.Errorf("log mailer output: %q", out)
	}
	if strings.Contains(out, "who@example.test") {
		t.Errorf("recipient logged: %q", out)
	}
}

func TestNoneWarnsWithoutTheLink(t *testing.T) {
	log, buf := capture()
	for _, name := range []string{"none", "", "anything-else"} {
		buf.Reset()
		if err := New(name, log).SendPasswordReset(context.Background(), "who@example.test", "http://x/reset?token=abc"); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		if !strings.Contains(out, "level=WARN") || strings.Contains(out, "token=abc") || strings.Contains(out, "who@example.test") {
			t.Errorf("none mailer (%q) output: %q", name, out)
		}
	}
}
