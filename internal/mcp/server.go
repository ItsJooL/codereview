package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
)

// Request is a JSON-RPC 2.0 request.
type Request struct {
	JSONRPC string                 `json:"jsonrpc"`
	ID      interface{}            `json:"id"`
	Method  string                 `json:"method"`
	Params  interface{}            `json:"params,omitempty"`
	Meta    map[string]interface{} `json:"_meta,omitempty"`
	// Notification is true when the JSON object omitted id. Notifications must
	// never receive a response, even when the handler returns a result/error.
	Notification bool `json:"-"`
}

// Response is a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Result  interface{} `json:"result,omitempty"`
	Error   *RPCError   `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ProgressParams for MCP progress notifications.
type ProgressParams struct {
	ProgressToken interface{} `json:"progressToken"`
	Progress      int         `json:"progress"`
}

// Server handles MCP stdio JSON-RPC communication.
type Server struct {
	reader   *bufio.Scanner
	writer   *json.Encoder
	mu       sync.Mutex
	wg       sync.WaitGroup
	activeMu sync.Mutex
	active   map[string]context.CancelFunc
}

// New creates a new MCP server using stdin/stdout.
func New() *Server {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	return &Server{
		reader: scanner,
		writer: json.NewEncoder(os.Stdout),
		active: make(map[string]context.CancelFunc),
	}
}

// NewWithIO creates an MCP server using the supplied streams. It is useful for
// embedding the transport and for protocol-level tests.
func NewWithIO(reader io.Reader, writer io.Writer) *Server {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	return &Server{
		reader: scanner,
		writer: json.NewEncoder(writer),
		active: make(map[string]context.CancelFunc),
	}
}

// HandlerResult represents either a successful result or an RPC error.
type HandlerResult struct {
	Result interface{}
	Error  *RPCError
	IsNil  bool
}

// Run starts the MCP server loop.
func (s *Server) Run(ctx context.Context, handler func(context.Context, Request) HandlerResult) error {
	lines := make(chan []byte)
	scanErr := make(chan error, 1)
	go func() {
		defer close(lines)
		for s.reader.Scan() {
			line := append([]byte(nil), s.reader.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
		scanErr <- s.reader.Err()
	}()

	for {
		var line []byte
		var ok bool
		select {
		case <-ctx.Done():
			s.cancelAll()
			return nil
		case line, ok = <-lines:
			if !ok {
				return <-scanErr
			}
		}
		if len(line) == 0 {
			continue
		}

		var req Request
		if err := json.Unmarshal(line, &req); err != nil {

			s.send(Response{
				JSONRPC: "2.0",
				Error:   &RPCError{Code: -32700, Message: "Parse error"},
			})
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(line, &fields); err == nil {
			_, hasID := fields["id"]
			req.Notification = !hasID
		}
		if req.Method == "notifications/cancelled" {
			s.cancelRequest(req.Params)
			continue
		}

		requestCtx, cancel := context.WithCancel(ctx)
		key := requestIDKey(req.ID)
		if key != "" {
			s.activeMu.Lock()
			if s.active == nil {
				s.active = make(map[string]context.CancelFunc)
			}
			s.active[key] = cancel
			s.activeMu.Unlock()
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer cancel()
			if key != "" {
				defer func() {
					s.activeMu.Lock()
					delete(s.active, key)
					s.activeMu.Unlock()
				}()
			}
			result := handler(requestCtx, req)

			if req.Notification || result.IsNil {
				return
			}

			if result.Error != nil {
				s.send(Response{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   result.Error,
				})
			} else {
				s.send(Response{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result:  result.Result,
				})
			}
		}()
	}
}

func requestIDKey(id interface{}) string {
	if id == nil {
		return ""
	}
	return fmt.Sprintf("%v", id)
}

func (s *Server) cancelRequest(params interface{}) {
	values, ok := params.(map[string]interface{})
	if !ok {
		return
	}
	key := requestIDKey(values["requestId"])
	if key == "" {
		return
	}
	s.activeMu.Lock()
	cancel := s.active[key]
	s.activeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) cancelAll() {
	s.activeMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.active))
	for _, cancel := range s.active {
		cancels = append(cancels, cancel)
	}
	s.activeMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// SendNotification sends a notification (no ID, no response expected).
func (s *Server) SendNotification(method string, params interface{}) {
	notif := map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	s.send(notif)
}

// SendProgress sends a progress notification.
func (s *Server) SendProgress(token interface{}, progress int) {
	s.SendNotification("notifications/progress", ProgressParams{
		ProgressToken: token,
		Progress:      progress,
	})
}

func (s *Server) send(v interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writer.Encode(v)
}

// Wait blocks until all pending handlers complete.
func (s *Server) Wait() {
	s.wg.Wait()
}
