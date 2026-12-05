package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/compaction"
)

func TestTaskChatSessionKeys(t *testing.T) {
	for transcript, key := range map[string]string{
		"exp1-main": "main:0", "exp10-main-s3": "main:3", "exp1-planner": "plan",
		"exp1-goals": "plan", "exp2-worker-i5": "intent:5", "exp2-compactor": "", "conversation-1": "",
	} {
		if got := transcriptSessionKey(transcript); got != key {
			t.Errorf("%q: got %q want %q", transcript, got, key)
		}
	}
	for _, key := range []string{"main:-1", "main:+1", "main:01", "intent:0", "intent:01", "system", "main:abc"} {
		if _, ok := taskSessionRole(key); ok {
			t.Errorf("accepted invalid key %q", key)
		}
	}
}

func TestTaskChatModelsAreIsolatedAndConfigureEachRun(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer m.Close()
	first, err := m.CreateTask("chat model isolation", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.CreateTask("other task", "test", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := parseTaskID(first.ID)
	secondID, _ := parseTaskID(second.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(firstID); _ = m.pg.DeleteTask(secondID) })
	worker1, err := first.Store.AddNode(db.KindIntent, map[string]any{"action": "test"}, 1, "open", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	worker2, err := first.Store.AddNode(db.KindIntent, map[string]any{"action": "test2"}, 1, "open", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	seg, err := first.Store.NewMainSession()
	if err != nil {
		t.Fatal(err)
	}
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	p1, err := m.pg.SaveProfile(&db.LLMProfile{Name: "chat-test-a-" + first.ID, Format: "openai", Model: "model-a", APIKey: "test-key", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := m.pg.SaveProfile(&db.LLMProfile{Name: "chat-test-b-" + first.ID, Format: "openai", Model: "model-b", APIKey: "test-key", Streaming: false})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteProfile(p1); _ = m.pg.DeleteProfile(p2) })
	providerA, providerB := &scriptedLLMProvider{}, &scriptedLLMProvider{}
	s.provByProfile[p1] = &provEntry{prov: providerA, cfg: agent.Config{Model: "model-a", Stream: true, Vision: "on", MaxTokens: 2048, ContextWindowK: 64}}
	s.provByProfile[p2] = &provEntry{prov: providerB, cfg: agent.Config{Model: "model-b", Stream: false, Vision: "off", MaxTokens: 4096, ContextWindowK: 128}}
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	request := func(taskID, key, profile string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"session":%q,"profile_id":%s}`, key, profile)
		r := httptest.NewRequest(http.MethodPut, "/api/tasks/"+taskID+"/llm/session", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status=%d want=%d body=%s", body, w.Code, want, w.Body.String())
		}
	}
	key1, key2 := fmt.Sprintf("intent:%d", worker1), fmt.Sprintf("intent:%d", worker2)
	request(first.ID, key1, fmt.Sprint(p1), 200)
	request(first.ID, key2, fmt.Sprint(p2), 200)
	request(first.ID, "main:0", fmt.Sprint(p1), 200)
	request(first.ID, fmt.Sprintf("main:%d", seg.Seq), fmt.Sprint(p2), 200)
	request(first.ID, "plan", fmt.Sprint(p2), 200)
	if !s.taskChatModelAvailable(first, "main:0") || s.taskChatModelAvailable(second, "main:0") {
		t.Fatal("main chat availability leaked across tasks")
	}
	if s.taskRoleChatModelAvailable(first, "mainagent") {
		t.Fatal("main-agent admission must check the exact conversation segment")
	}
	request(second.ID, key1, fmt.Sprint(p1), 404)
	request(first.ID, "main:9999", fmt.Sprint(p1), 404)
	request(first.ID, "intent:0", fmt.Sprint(p1), 400)
	request(first.ID, key1, "999999999", 400)
	profiles, err := m.pg.TaskSessionProfiles(firstID)
	if err != nil || len(profiles) != 5 || profiles[key1] != p1 || profiles[key2] != p2 {
		t.Fatalf("bad persisted choices: %v %v", profiles, err)
	}
	others, err := m.pg.TaskSessionProfiles(secondID)
	if err != nil || len(others) != 0 {
		t.Fatalf("choice leaked into second task: %v %v", others, err)
	}
	runtime := &taskLLMRuntime{s: s, taskID: first.ID, agentKey: "worker"}
	opts := agentcore.Options{Provider: runtime, SessionID: agent.WorkerSessionID(first.Store.ID(), worker1), Compaction: &compaction.Config{ContextWindow: 200000}}
	ctx, err := runtime.ConfigureSession(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Provider != providerA || opts.NonStreaming || !opts.Vision || opts.MaxTokens != 2048 || opts.Compaction.ContextWindow != 64000 || llmrec.TaskIDFrom(ctx) != first.ID {
		t.Fatalf("wrong model settings: %+v", opts)
	}
	request(first.ID, key1, fmt.Sprint(p2), 200)
	if opts.Provider != providerA {
		t.Fatal("switch changed the in-flight run")
	}
	next := agentcore.Options{Provider: runtime, SessionID: opts.SessionID, Compaction: &compaction.Config{}}
	if _, err := runtime.ConfigureSession(context.Background(), &next); err != nil {
		t.Fatal(err)
	}
	if next.Provider != providerB || !next.NonStreaming || next.Vision || next.MaxTokens != 4096 || next.Compaction.ContextWindow != 128000 {
		t.Fatalf("switch did not configure the next run: %+v", next)
	}
	request(first.ID, key1, "null", 200)
	inherit := agentcore.Options{Provider: runtime, SessionID: opts.SessionID}
	if _, err := runtime.ConfigureSession(context.Background(), &inherit); err != nil || inherit.Provider != runtime {
		t.Fatalf("reset did not restore inheritance: %v", err)
	}
	// The public response must include each chat's choice after a reload.
	r := httptest.NewRequest(http.MethodGet, "/api/tasks/"+first.ID+"/llm/resolution", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var response struct {
		Sessions map[string]taskLLMResolution `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 {
		t.Fatalf("resolution: %d %s", w.Code, w.Body.String())
	}
	if response.Sessions[key2].Model != "model-b" || response.Sessions["main:0"].Model != "model-a" {
		t.Fatalf("wrong chat resolutions: %+v", response.Sessions)
	}
	if err := m.pg.DeleteProfile(p2); err != nil {
		t.Fatal(err)
	}
	remaining, err := m.pg.TaskSessionProfiles(firstID)
	if err != nil || len(remaining) != 1 || remaining["main:0"] != p1 {
		t.Fatalf("deleted profile refs not cleaned: %v %v", remaining, err)
	}
}
