package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/LucasUltremare/brine/internal/session"
)

// maxInput is the most text one call may type into a session.
const maxInput = 8 << 10

// sendInput: POST /api/v1/sessions/{id}/input {"text": "...", "enter": true}
// types text into the session's CLI (as a paste) and, with enter, submits it.
// The preview's Select mode sends what the person asked through it.
func (s *Server) sendInput(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text  string `json:"text"`
		Enter bool   `json:"enter"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*maxInput)
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	text := cleanInput(req.Text)
	switch {
	case strings.TrimSpace(text) == "":
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("the text is empty")))
		return
	case len(text) > maxInput:
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("the text is too long (at most 8 KB)")))
		return
	}
	var keys []string
	if req.Enter {
		keys = []string{"Enter"}
	}
	if err := s.M.SendInput(r.Context(), r.PathValue("id"), text, keys, false); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanInput keeps text a paste: no escape sequences (one could end the
// bracketed paste and type keys) and no other control characters but line
// breaks and tabs. Part of it can come from a page in the preview.
func cleanInput(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			return -1
		}
		return r
	}, s)
}
