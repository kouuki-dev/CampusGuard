package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"campusguard/internal/network"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeAPIError(w http.ResponseWriter, e *APIError) {
	if e == nil {
		e = NewError(500, "INTERNAL_ERROR", "服务器内部错误", nil)
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	writeJSON(w, e.HTTPStatus, ErrorResponse{Error: Error{
		Code:    e.Code,
		Message: e.Message,
		Details: details,
	}})
}

func handleErr(w http.ResponseWriter, err error) {
	var ae *APIError
	if errors.As(err, &ae) {
		writeAPIError(w, ae)
		return
	}
	writeAPIError(w, NewError(500, "INTERNAL_ERROR", "服务器内部错误", nil))
}

func decodeBody(r *http.Request, v any, optional bool) *APIError {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return NewError(413, "BODY_TOO_LARGE", "请求体超过 64 KiB 上限", nil)
		}
		return NewError(400, "VALIDATION_ERROR", "无法读取请求体", nil)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		if optional {
			return nil
		}
		return NewError(400, "VALIDATION_ERROR", "请求体不能为空", nil)
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return NewError(413, "BODY_TOO_LARGE", "请求体超过 64 KiB 上限", nil)
	}
	if err := json.Unmarshal(trimmed, v); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			field := typeErr.Field
			if field == "" {
				field = "body"
			}
			return NewError(400, "VALIDATION_ERROR", "字段类型错误", map[string]any{"field": field})
		}
		return NewError(400, "VALIDATION_ERROR", "JSON 格式错误", nil)
	}
	return nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := s.deps.Daemon.Status()
	st.CSRFToken = csrfTokenFrom(r)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.deps.Daemon.Config())
	case http.MethodPut:
		var req SaveConfigRequest
		if aerr := decodeBody(r, &req, false); aerr != nil {
			writeAPIError(w, aerr)
			return
		}
		resp, err := s.deps.Daemon.SaveConfig(req)
		if err != nil {
			handleErr(w, err)
			return
		}
		resp.Status.CSRFToken = csrfTokenFrom(r)
		writeJSON(w, http.StatusOK, resp)
	case http.MethodDelete:
		var req struct{}
		if aerr := decodeBody(r, &req, true); aerr != nil {
			writeAPIError(w, aerr)
			return
		}
		resp, err := s.deps.Daemon.Clear()
		if err != nil {
			handleErr(w, err)
			return
		}
		resp.Status.CSRFToken = csrfTokenFrom(r)
		writeJSON(w, http.StatusOK, resp)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeAPIError(w, NewError(405, "METHOD_NOT_ALLOWED", "不支持的请求方法", nil))
	}
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if aerr := decodeBody(r, &req, true); aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	resp, err := s.deps.Daemon.Check(r.Context())
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	if aerr := decodeBody(r, &req, true); aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	st, err := s.deps.Daemon.Pause(req.Reason)
	if err != nil {
		handleErr(w, err)
		return
	}
	st.CSRFToken = csrfTokenFrom(r)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if aerr := decodeBody(r, &req, true); aerr != nil {
		writeAPIError(w, aerr)
		return
	}
	st, err := s.deps.Daemon.Resume(r.Context())
	if err != nil {
		handleErr(w, err)
		return
	}
	st.CSRFToken = csrfTokenFrom(r)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeAPIError(w, NewError(400, "VALIDATION_ERROR", "limit 必须为 1 到 1000 的整数", map[string]any{"field": "limit"}))
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}
	resp, err := s.deps.Daemon.Logs(limit)
	if err != nil {
		handleErr(w, err)
		return
	}
	if resp.Lines == nil {
		resp.Lines = []string{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInterfaces(w http.ResponseWriter, r *http.Request) {
	resp, err := s.deps.Daemon.Interfaces()
	if err != nil {
		handleErr(w, err)
		return
	}
	if resp.Interfaces == nil {
		resp.Interfaces = []network.Interface{}
	}
	writeJSON(w, http.StatusOK, resp)
}
