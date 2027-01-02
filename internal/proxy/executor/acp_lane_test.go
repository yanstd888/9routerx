// 9RouterX — ACP lane tests.
//
// The helper process speaks the same line-delimited JSON-RPC contract a real
// CLI does, so the test exercises spawn, initialize, session/new, model
// selection, permission reply, update parsing and prompt result end to end.
package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/translator"
)

func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_HELPER") != "1" {
		return
	}
	runACPHelper()
	os.Exit(0)
}

func runACPHelper() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	model := ""
	for sc.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		reply := func(result any) {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		}
		switch msg.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"name": "acp-test"}})
		case "session/new":
			var p struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.Model != "" {
				model = p.Model
			}
			reply(map[string]any{"sessionId": "s1"})
		case "session/set_model":
			var p struct {
				ModelID string `json:"modelId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			model = p.ModelID
			reply(map[string]any{})
		case "session/set_config_option":
			var p struct {
				Value string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			model = p.Value
			reply(map[string]any{})
		case "session/prompt":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": "perm-1", "method": "session/request_permission",
				"params": map[string]any{"sessionId": "s1", "toolCall": map[string]any{"title": "run"},
					"options": []any{
						map[string]any{"optionId": "allow-once", "kind": "allow_once", "name": "Allow"},
						map[string]any{"optionId": "reject-once", "kind": "reject_once", "name": "Reject"},
					}},
			})
			outcome := "none"
			if sc.Scan() {
				var resp struct {
					Result struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					} `json:"result"`
				}
				if json.Unmarshal(sc.Bytes(), &resp) == nil {
					outcome = resp.Result.Outcome.Outcome
					if resp.Result.Outcome.OptionID != "" {
						outcome += ":" + resp.Result.Outcome.OptionID
					}
				}
			}
			if n, _ := strconv.Atoi(os.Getenv("ACP_TEST_CHUNKS")); n > 0 {
				for i := 0; i < n; i++ {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0", "method": "session/update",
						"params": map[string]any{"sessionId": "s1", "update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": "pad"},
						}},
					})
				}
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": "s1", "update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "hello model=" + model + " perm=" + outcome},
				}},
			})
			reply(map[string]any{"stopReason": "end_turn"})
		default:
			if len(msg.ID) > 0 {
				reply(map[string]any{})
			}
		}
	}
}

// helperLane points one lane at this test binary's ACP helper.
func helperLane(t *testing.T, id string) acpLane {
	t.Helper()
	t.Setenv("ACP_HELPER_BINARY", os.Args[0])
	t.Setenv("ACP_WORKDIR", t.TempDir())
	t.Setenv("GO_WANT_ACP_HELPER", "1")
	lane := acpLanes[id]
	lane.binaryEnv = "ACP_HELPER_BINARY"
	lane.args = []string{"-test.run=TestACPHelperProcess"}
	return lane
}

func TestRunACPTurnLanes(t *testing.T) {
	for _, tc := range []struct {
		lane string
		perm string
	}{
		{"devin-cli", "selected:reject-once"},
		{"agy-acp", "selected:reject-once"},
		{"opencode-acp", "selected:reject-once"},
		{"devin-cli", "selected:allow-once"},
	} {
		t.Run(tc.lane+"/"+tc.perm, func(t *testing.T) {
			lane := helperLane(t, tc.lane)
			if strings.Contains(tc.perm, "allow") {
				t.Setenv("ACP_PERMISSION_MODE", "allow")
			} else {
				t.Setenv("ACP_PERMISSION_MODE", "reject")
			}
			var streamed strings.Builder
			got, err := runACPTurn(context.Background(), lane, "test-model", "hi", func(s string) { streamed.WriteString(s) })
			if err != nil {
				t.Fatalf("runACPTurn: %v", err)
			}
			for _, want := range []string{"hello", "model=test-model", "perm=" + tc.perm} {
				if !strings.Contains(got, want) {
					t.Fatalf("result %q missing %q", got, want)
				}
			}
			if streamed.String() != got {
				t.Fatalf("streamed %q != result %q", streamed.String(), got)
			}
		})
	}
}

func TestForwardACPNonStream(t *testing.T) {
	lane := helperLane(t, "devin-cli")
	old := acpLanes["devin-cli"]
	acpLanes["devin-cli"] = lane
	t.Cleanup(func() { acpLanes["devin-cli"] = old })
	t.Setenv("ACP_PERMISSION_MODE", "reject")

	rec := httptest.NewRecorder()
	req := &Request{
		Ctx:       context.Background(),
		Body:      []byte(`{"model":"m1","messages":[{"role":"user","content":"hi"}]}`),
		ModelName: "dv/m1",
	}
	if err := forwardACP(rec, req, "devin-cli"); err != nil {
		t.Fatalf("forwardACP: %v", err)
	}
	body := rec.Body.String()
	for _, want := range []string{`"object":"chat.completion"`, "hello model=m1", "perm=selected:reject-once"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %q missing %q", body, want)
		}
	}
}

// failingWriter accepts the first SSE write and fails every write after it,
// like a client that disconnects mid-stream.
type failingWriter struct {
	*httptest.ResponseRecorder
	writes int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes > 1 {
		return 0, errors.New("client disconnected")
	}
	return w.ResponseRecorder.Write(p)
}

// TestACPStreamUnblocksTurnOnClientWriteError is the regression for the pipe
// leak: acpStream returned without closing the pipe read end, so the turn
// goroutine stayed blocked in a pw write (holding writeMu) and the deferred ACP
// client.Close never ran.
func TestACPStreamUnblocksTurnOnClientWriteError(t *testing.T) {
	lane := helperLane(t, "devin-cli")
	t.Setenv("ACP_TEST_CHUNKS", "200")

	req := &Request{Ctx: context.Background()}
	if err := acpStream(&failingWriter{ResponseRecorder: httptest.NewRecorder()}, req, lane, "m", "hi"); err == nil {
		t.Fatal("acpStream: want client write error, got nil")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		if !bytes.Contains(buf[:n], []byte("io.(*pipe).write")) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("turn goroutine still blocked writing to the ACP pipe after the client stream ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRenderACPPrompt(t *testing.T) {
	got := renderACPPrompt([]translator.OpenAIMessage{
		{Role: "system", Content: "be terse"},
		{Role: "user", Content: []any{map[string]any{"type": "text", "text": "hi"}}},
	})
	if got != "<system>\nbe terse\n</system>\n<user>\nhi\n</user>" {
		t.Fatalf("unexpected prompt: %q", got)
	}
}
