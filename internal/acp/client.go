// 9RouterX — ACP stdio transport.
//
// Agent Client Protocol is newline-delimited JSON-RPC 2.0 over a child
// process's stdin/stdout. This package keeps only the mechanics the CLI lanes
// need: request correlation, notifications, and responses to the agent's
// server-initiated requests. Provider-specific spawning stays in the executor.
//
// Ported from 9router-go internal/acp/client.go, trimmed to the stdio lane.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
)

const maxLineBytes = 16 << 20

// RPCMessage is the envelope exchanged with an ACP subprocess.
type RPCMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("acp error %d: %s", e.Code, e.Message) }

// JSON-RPC codes ACP agents use for protocol-level refusals.
const (
	RPCMethodNotFound = -32601
	RPCInvalidParams  = -32602
)

// Notification is an unsolicited method+params from the agent.
type Notification struct {
	Method string
	Params json.RawMessage
}

// RequestHandler answers a server-initiated request (for example
// session/request_permission). Returning a nil error writes a result; a
// non-nil *RPCError writes an error response.
type RequestHandler func(method string, params json.RawMessage) (any, *RPCError)

type rpcRequest struct{ resp chan RPCMessage }

// Client owns one ACP subprocess and multiplexes JSON-RPC traffic.
type Client struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[string]*rpcRequest
	nextID  atomic.Int64

	notifyCh chan Notification
	done     chan struct{}
	waitDone chan struct{}

	handlerMu sync.RWMutex
	handler   RequestHandler

	errMu      sync.Mutex
	exitErr    error
	stderrTail []byte
}

// Start spawns cmd and begins reading its stdout/stderr.
func Start(cmd *exec.Cmd) (*Client, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("acp stderr pipe: %w", err)
	}
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("acp start: %w", err)
	}
	c := &Client{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   stdout,
		stderr:   stderr,
		pending:  make(map[string]*rpcRequest),
		notifyCh: make(chan Notification, 256),
		done:     make(chan struct{}),
		waitDone: make(chan struct{}),
	}
	go c.readLoop()
	go c.waitLoop()
	go c.drainStderr()
	return c, nil
}

// SetRequestHandler installs the responder for server-initiated requests.
func (c *Client) SetRequestHandler(h RequestHandler) {
	c.handlerMu.Lock()
	c.handler = h
	c.handlerMu.Unlock()
}

func (c *Client) getHandler() RequestHandler {
	c.handlerMu.RLock()
	defer c.handlerMu.RUnlock()
	return c.handler
}

func (c *Client) drainStderr() {
	buf := make([]byte, 32*1024)
	for {
		n, err := c.stderr.Read(buf)
		if n > 0 {
			c.appendStderr(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) appendStderr(p []byte) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if len(c.stderrTail) < 8*1024 {
		c.stderrTail = append(c.stderrTail, p...)
		if len(c.stderrTail) > 8*1024 {
			c.stderrTail = c.stderrTail[:8*1024]
		}
	}
}

func (c *Client) waitLoop() {
	err := c.cmd.Wait()
	c.errMu.Lock()
	c.exitErr = err
	c.errMu.Unlock()
	close(c.waitDone)
	c.closeDone()
}

func (c *Client) closeDone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
	default:
		close(c.done)
	}
}

func (c *Client) readLoop() {
	defer c.closeDone()
	scanner := bufio.NewScanner(c.stdout)
	scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
	for scanner.Scan() {
		c.dispatch(scanner.Bytes())
	}
}

func (c *Client) dispatch(line []byte) {
	var msg RPCMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return // banner / non-JSON output
	}
	if msg.Method != "" && len(msg.ID) > 0 {
		go c.answerServerRequest(msg)
		return
	}
	if msg.Method != "" {
		n := Notification{Method: msg.Method, Params: msg.Params}
		select {
		case c.notifyCh <- n:
		case <-c.done:
		}
		return
	}
	if len(msg.ID) == 0 {
		return
	}
	key := string(msg.ID)
	c.mu.Lock()
	req := c.pending[key]
	delete(c.pending, key)
	c.mu.Unlock()
	if req != nil {
		select {
		case req.resp <- msg:
		default:
		}
	}
}

func (c *Client) answerServerRequest(msg RPCMessage) {
	h := c.getHandler()
	var result any
	var rpcErr *RPCError
	if h == nil {
		rpcErr = &RPCError{Code: RPCMethodNotFound, Message: "method not supported: " + msg.Method}
	} else {
		result, rpcErr = h(msg.Method, msg.Params)
	}
	_ = c.Respond(msg.ID, result, rpcErr)
}

// Call sends a request and waits for its correlated response.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	idBytes, _ := json.Marshal(id)
	payload, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  any             `json:"params,omitempty"`
	}{"2.0", idBytes, method, params})
	if err != nil {
		return nil, fmt.Errorf("acp marshal %s: %w", method, err)
	}
	ch := make(chan RPCMessage, 1)
	c.mu.Lock()
	c.pending[string(idBytes)] = &rpcRequest{resp: ch}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, string(idBytes))
		c.mu.Unlock()
	}()

	c.writeMu.Lock()
	_, err = fmt.Fprintf(c.stdin, "%s\n", payload)
	c.writeMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("acp write %s: %w", method, err)
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-c.done:
		return nil, c.ProcessError()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Respond writes a response to a server-initiated request.
func (c *Client) Respond(id json.RawMessage, result any, rpcErr *RPCError) error {
	resp := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = fmt.Fprintf(c.stdin, "%s\n", payload)
	return err
}

// Notifications exposes the agent's notification stream. The consumer must
// keep reading; delivery applies backpressure to the agent rather than
// silently dropping stream text.
func (c *Client) Notifications() <-chan Notification { return c.notifyCh }

// Done is closed when the subprocess has exited.
func (c *Client) Done() <-chan struct{} { return c.done }

// ProcessError describes why the subprocess is gone.
func (c *Client) ProcessError() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	if c.exitErr != nil && len(c.stderrTail) > 0 {
		return fmt.Errorf("acp subprocess exited: %w (stderr: %s)", c.exitErr, c.stderrTail)
	}
	if c.exitErr != nil {
		return fmt.Errorf("acp subprocess exited: %w", c.exitErr)
	}
	return fmt.Errorf("acp subprocess exited")
}

// Close terminates the subprocess and releases its pipes. Idempotent.
func (c *Client) Close() {
	c.closeDone()
	_ = c.stdin.Close()
	_ = c.stdout.Close()
	_ = c.stderr.Close()
	if c.cmd == nil || c.cmd.Process == nil {
		return
	}
	killProcessTree(c.cmd)
	<-c.waitDone
}
