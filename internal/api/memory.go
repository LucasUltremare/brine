package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/LucasUltremare/brine/internal/memory"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// Memory routes (docs/memory-design.md, "API"). Every one answers 404
// {"error":"memory is off"} while memory is off.

func (s *Server) memoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/memory", s.listMemory)
	mux.HandleFunc("POST /api/v1/memory", s.addMemory)
	mux.HandleFunc("DELETE /api/v1/memory", s.forgetMemories)
	mux.HandleFunc("GET /api/v1/memory/status", s.memoryStatus)
	mux.HandleFunc("GET /api/v1/memory/brief", s.memoryBrief)
	mux.HandleFunc("GET /api/v1/memory/{id}", s.getMemory)
	mux.HandleFunc("PATCH /api/v1/memory/{id}", s.patchMemory)
	mux.HandleFunc("DELETE /api/v1/memory/{id}", s.forgetMemory)
}

// memoryStore is the open memory, or nil after answering 404 (off) or the
// error.
func (s *Server) memoryStore(w http.ResponseWriter, r *http.Request) *memory.Store {
	st, err := s.Memory.Store(r.Context())
	if err != nil {
		writeErr(w, err)
		return nil
	}
	if st == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "memory is off"})
		return nil
	}
	return st
}

func memErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, memory.ErrNotFound):
		err = errors.Join(store.ErrNotFound, err)
	case errors.Is(err, memory.ErrBadInput), errors.Is(err, memory.ErrTooLong), errors.Is(err, memory.ErrSecretDump):
		err = errors.Join(session.ErrBadRequest, err)
	case errors.Is(err, memory.ErrFull):
		err = errors.Join(session.ErrConflict, err)
	}
	writeErr(w, err)
}

// project resolves ?project= (name or id); "" is every project.
func (s *Server) memoryProject(ctx context.Context, v string) (store.Project, error) {
	if v == "" {
		return store.Project{}, nil
	}
	p, err := s.M.Store().Project(ctx, v)
	if err != nil || p.Name == session.AgentProject {
		return p, errors.Join(store.ErrNotFound, errors.New("no project "+strconv.Quote(v)))
	}
	return p, nil
}

func (s *Server) listMemory(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	p, err := s.memoryProject(ctx, q.Get("project"))
	if err != nil {
		writeErr(w, err)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if text := q.Get("q"); text != "" {
		hits, err := st.Search(ctx, memory.Query{Text: text, ProjectID: p.ID, CallerProject: p.ID, Kind: q.Get("kind"), Limit: limit})
		if err != nil {
			memErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"results": hits})
		return
	}
	var before time.Time
	if b := q.Get("before"); b != "" {
		ms, err := strconv.ParseInt(b, 10, 64)
		if err != nil {
			writeErr(w, errors.Join(session.ErrBadRequest, errors.New("before is a time in Unix milliseconds")))
			return
		}
		before = time.UnixMilli(ms)
	}
	ms, err := st.List(ctx, memory.ListQuery{ProjectID: p.ID, Kind: q.Get("kind"), Limit: limit, Before: before})
	if err != nil {
		memErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"memories": ms})
}

type memoryBody struct {
	Kind    string   `json:"kind"`
	Project string   `json:"project"`
	Body    string   `json:"body"`
	Links   []string `json:"links"`
	Pinned  bool     `json:"pinned"`
}

func (s *Server) addMemory(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	var req memoryBody
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	p, err := s.memoryProject(ctx, req.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	res, err := st.Write(ctx, memory.WriteRequest{ProjectID: p.ID, ProjectName: p.Name, Kind: req.Kind, Body: req.Body,
		Author: memory.AuthorUser, Links: req.Links, Pinned: req.Pinned})
	if err != nil {
		memErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) getMemory(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	d, err := st.Related(r.Context(), r.PathValue("id"), "", false)
	if err != nil {
		memErr(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) patchMemory(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	var req struct {
		Body   *string  `json:"body"`
		Kind   *string  `json:"kind"`
		Pinned *bool    `json:"pinned"`
		Links  []string `json:"links"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	m, err := st.Update(r.Context(), r.PathValue("id"), memory.Patch{Body: req.Body, Kind: req.Kind, Pinned: req.Pinned, Links: req.Links}, memory.AuthorUser)
	if err != nil {
		memErr(w, err)
		return
	}
	writeJSON(w, 200, m)
}

func (s *Server) forgetMemory(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	if err := st.ForgetID(r.Context(), r.PathValue("id"), who(r)); err != nil {
		memErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetMemories forgets a project's memories (?project=) or all
// (?all=true); the body must be {"confirm":"forget"}.
func (s *Server) forgetMemories(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if err := decode(r, &req); err != nil || req.Confirm != "forget" {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New(`send {"confirm":"forget"} to forget`)))
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	var n int
	var err error
	switch {
	case q.Get("all") == "true" && q.Get("project") == "":
		n, err = st.ForgetAll(ctx, who(r))
	case q.Get("project") != "" && q.Get("all") == "":
		// A removed project's memories can still be forgotten by its id.
		id := q.Get("project")
		if p, perr := s.memoryProject(ctx, id); perr == nil {
			id = p.ID
		}
		n, err = st.ForgetProject(ctx, id, who(r))
	default:
		err = errors.Join(session.ErrBadRequest, errors.New("give project or all=true"))
	}
	if err != nil {
		memErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]int{"forgotten": n})
}

func (s *Server) memoryStatus(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	stat, err := st.Status(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "status": stat, "brief": s.memorySettings(r.Context()).Brief})
}

func (s *Server) memoryBrief(w http.ResponseWriter, r *http.Request) {
	st := s.memoryStore(w, r)
	if st == nil {
		return
	}
	ctx := r.Context()
	p, err := s.memoryProject(ctx, r.URL.Query().Get("project"))
	if err != nil || p.ID == "" {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("give a project")))
		return
	}
	b, err := st.MakeBrief(ctx, p.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"project": p.Name, "on": s.Memory.BriefOn(ctx, p.ID), "brief": b})
}

// MemorySettings is Settings → Memory.
type MemorySettings struct {
	Enabled bool `json:"enabled"`
	Brief   bool `json:"brief"`
	// ProjectBrief overrides Brief per project id (absent: the global one).
	ProjectBrief map[string]bool `json:"project_brief,omitempty"`
}

func (s *Server) memorySettings(ctx context.Context) MemorySettings {
	st := s.M.Store()
	ms := MemorySettings{Enabled: s.Memory.Enabled(ctx)}
	v, _, _ := st.Setting(ctx, memory.SettingBrief)
	ms.Brief = v == "true"
	return ms
}

// setMemorySettings applies PATCH /settings {"memory": ...}.
func (s *Server) setMemorySettings(ctx context.Context, by string, req *memorySettingsPatch) error {
	if s.Memory == nil {
		return errors.Join(session.ErrConflict, errors.New("memory is not available"))
	}
	st := s.M.Store()
	perProject := map[string]bool{}
	for id, on := range req.ProjectBrief {
		p, err := st.Project(ctx, id)
		if err != nil {
			return errors.Join(session.ErrBadRequest, errors.New("no project "+strconv.Quote(id)))
		}
		perProject[p.ID] = on
	}
	set := func(key string, v bool, action string) error {
		if err := st.SetSetting(ctx, key, strconv.FormatBool(v)); err != nil {
			return err
		}
		if s.Orch != nil {
			s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: by, Action: action, Target: key, Detail: strconv.FormatBool(v), Outcome: "ok"})
		}
		return nil
	}
	if req.Enabled != nil {
		if err := set(memory.SettingEnabled, *req.Enabled, "set_memory"); err != nil {
			return err
		}
		if *req.Enabled {
			// Turning it on creates memory.db.
			if _, err := s.Memory.Store(ctx); err != nil {
				return err
			}
		}
	}
	if req.Brief != nil {
		if err := set(memory.SettingBrief, *req.Brief, "set_memory_brief"); err != nil {
			return err
		}
	}
	for id, on := range perProject {
		if err := set(memory.SettingBriefProject+id, on, "set_memory_brief"); err != nil {
			return err
		}
	}
	return nil
}

type memorySettingsPatch struct {
	Enabled      *bool           `json:"enabled"`
	Brief        *bool           `json:"brief"`
	ProjectBrief map[string]bool `json:"project_brief"`
}
