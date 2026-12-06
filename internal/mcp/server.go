package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

type ToolHandler interface {
	ListTools() []ToolDefinition
	CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (ToolCallResult, *RPCError)
}

type Server struct {
	name         string
	version      string
	instructions string
	tools        ToolHandler

	writeMu sync.Mutex
	out     *bufio.Writer

	cancelMu sync.Mutex
	inFlight map[string]context.CancelFunc
	wg       sync.WaitGroup
}

func NewServer(name, version, instructions string, tools ToolHandler) *Server {
	return &Server{
		name:         name,
		version:      version,
		instructions: instructions,
		tools:        tools,
		out:          bufio.NewWriter(os.Stdout),
		inFlight:     make(map[string]context.CancelFunc),
	}
}

// ServeStdio 并发读取 stdin 上的 JSON-RPC 报文并写回 stdout，退出时等待在途请求收敛。
func (s *Server) ServeStdio(ctx context.Context) error {
	reader := bufio.NewReader(os.Stdin)

	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				s.handleRawLine(ctx, trimmed)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
	}

	s.cancelAllInFlight()
	s.wg.Wait()
	return nil
}

func (s *Server) handleRawLine(parentCtx context.Context, raw []byte) {
	if raw[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(raw, &batch); err != nil {
			_ = s.writeResponse(Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &RPCError{Code: -32700, Message: fmt.Sprintf("Parse error: %v", err)},
			})
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			var responses []Response
			for _, item := range batch {
				if resp, ok := s.processSingle(parentCtx, item); ok {
					responses = append(responses, resp)
				}
			}
			if len(responses) > 0 {
				_ = s.writeRaw(responses)
			}
		}()
		return
	}

	// 单条请求异步派发，避免长耗时工具调用阻塞 ping、取消通知或并行查询
	copied := append([]byte(nil), raw...)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if resp, ok := s.processSingle(parentCtx, copied); ok {
			_ = s.writeResponse(resp)
		}
	}()
}

func (s *Server) processSingle(parentCtx context.Context, raw []byte) (Response, bool) {
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return Response{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &RPCError{Code: -32600, Message: fmt.Sprintf("Invalid Request: %v", err)},
		}, true
	}

	// 处理 JSON-RPC 通知（无 id）
	if len(bytes.TrimSpace(req.ID)) == 0 {
		s.handleNotification(req.Method, req.Params)
		return Response{}, false
	}

	reqKey := normalizeIDKey(req.ID)
	reqCtx, cancel := context.WithCancel(parentCtx)
	s.registerInFlight(reqKey, cancel)
	defer s.unregisterInFlight(reqKey, cancel)

	result, rpcErr := s.dispatch(reqCtx, req.Method, req.Params)
	if rpcErr != nil {
		return Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   rpcErr,
		}, true
	}
	return Response{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
	}, true
}

func (s *Server) handleNotification(method string, params json.RawMessage) {
	if method != "notifications/cancelled" {
		return
	}
	var payload struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(params, &payload); err != nil || len(payload.RequestID) == 0 {
		return
	}
	key := normalizeIDKey(payload.RequestID)
	s.cancelMu.Lock()
	cancel, ok := s.inFlight[key]
	s.cancelMu.Unlock()
	if ok {
		cancel()
	}
}

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *RPCError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		negotiated := "2025-03-26"
		if strings.HasPrefix(p.ProtocolVersion, "2024-") ||
			strings.HasPrefix(p.ProtocolVersion, "2025-") ||
			strings.HasPrefix(p.ProtocolVersion, "2026-") {
			negotiated = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": negotiated,
			"capabilities": map[string]any{
				"tools": map[string]any{
					"listChanged": false,
				},
			},
			"serverInfo": map[string]any{
				"name":    s.name,
				"version": s.version,
			},
			"instructions": s.instructions,
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{
			"tools": s.tools.ListTools(),
		}, nil

	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      struct {
				ProgressToken json.RawMessage `json:"progressToken,omitempty"`
			} `json:"_meta,omitempty"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
			return nil, &RPCError{Code: -32602, Message: "Invalid tools/call params: missing `name`"}
		}

		callCtx := ctx
		token := bytes.TrimSpace(p.Meta.ProgressToken)
		if len(token) > 0 && !bytes.Equal(token, []byte("null")) {
			tokenCopy := append(json.RawMessage(nil), token...)
			callCtx = WithProgress(ctx, func(progress float64, total *float64, message string) {
				payload := map[string]any{
					"progressToken": tokenCopy,
					"progress":      progress,
				}
				if total != nil {
					payload["total"] = *total
				}
				if message != "" {
					payload["message"] = message
				}
				_ = s.writeRaw(Notification{
					JSONRPC: "2.0",
					Method:  "notifications/progress",
					Params:  payload,
				})
			})
		}

		res, rpcErr := s.tools.CallTool(callCtx, p.Name, p.Arguments)
		if rpcErr != nil {
			return nil, rpcErr
		}
		return res, nil

	case "resources/list":
		return map[string]any{"resources": []any{}}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "prompts/list":
		return map[string]any{"prompts": []any{}}, nil

	default:
		return nil, &RPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", method)}
	}
}

func (s *Server) registerInFlight(key string, cancel context.CancelFunc) {
	s.cancelMu.Lock()
	s.inFlight[key] = cancel
	s.cancelMu.Unlock()
}

func (s *Server) unregisterInFlight(key string, cancel context.CancelFunc) {
	s.cancelMu.Lock()
	delete(s.inFlight, key)
	s.cancelMu.Unlock()
	cancel()
}

func (s *Server) cancelAllInFlight() {
	s.cancelMu.Lock()
	for _, cancel := range s.inFlight {
		cancel()
	}
	s.cancelMu.Unlock()
}

func (s *Server) writeResponse(resp Response) error {
	return s.writeRaw(resp)
}

func (s *Server) writeRaw(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.out.Write(data); err != nil {
		return err
	}
	if err := s.out.WriteByte('\n'); err != nil {
		return err
	}
	return s.out.Flush()
}

func normalizeIDKey(raw json.RawMessage) string {
	return string(bytes.TrimSpace(raw))
}
