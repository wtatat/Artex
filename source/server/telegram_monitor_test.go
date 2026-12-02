package server

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestTelegramMonitorRequiresAuthorizedPrivateSender(t *testing.T) {
	owners, err := telegramMonitorOwners("100,200")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		message string
		allowed bool
	}{
		{`{"chat":{"id":100,"type":"private"},"from":{"id":100}}`, true},
		{`{"chat":{"id":101,"type":"private"},"from":{"id":101}}`, false},
		{`{"chat":{"id":100,"type":"group"},"from":{"id":100}}`, false},
		{`{"chat":{"id":100,"type":"private"},"from":{"id":101}}`, false},
		{`{"chat":{"id":100,"type":"private"},"from":{"id":100,"is_bot":true}}`, false},
		{`{"chat":{"id":100,"type":"private"}}`, false},
	} {
		var update telegramMonitorUpdate
		if err := json.Unmarshal([]byte(`{"message":`+tc.message+`}`), &update); err != nil {
			t.Fatal(err)
		}
		if update.allowed(owners) != tc.allowed {
			t.Fatalf("unexpected access for %s", tc.message)
		}
	}
	if _, err := telegramMonitorOwners("100,invalid"); err == nil {
		t.Fatal("malformed allowlist accepted")
	}
}

func TestTelegramMonitorReadsTaskStatus(t *testing.T) {
	if os.Getenv("ARTEX_PG_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	task, err := m.CreateTask("Private task title", "Private description", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteTask(id)
	if err := m.pg.SetPaused(id, true); err != nil {
		t.Fatal(err)
	}
	s := &Server{m: m}
	want := "#" + task.ID + " — на паузе"
	if got := s.telegramMonitorReply(t.Context(), "/status "+task.ID); got != want {
		t.Fatalf("status = %q, want %q", got, want)
	}
	if got := s.telegramMonitorReply(t.Context(), "/tasks"); !strings.Contains(got, want) || strings.Contains(got, "Private") {
		t.Fatalf("unexpected task listing: %q", got)
	}
}
