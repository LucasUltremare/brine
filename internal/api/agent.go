package api

import (
	"errors"
	"net/http"
	"os"
	"os/user"
	"strconv"

	"github.com/LucasUltremare/brine/internal/orch"
	"github.com/LucasUltremare/brine/internal/session"
	"github.com/LucasUltremare/brine/internal/store"
)

// who names the person behind a request, for the audit log.
func who(r *http.Request) string {
	id := IdentityFrom(r.Context())
	if fromSocket(r.Context()) {
		return "user (cli)"
	}
	if id.Name != "" {
		return "user (" + id.Name + ")"
	}
	return "user"
}

func (s *Server) needOrch(w http.ResponseWriter) bool {
	if s.Orch == nil {
		writeErr(w, errors.Join(session.ErrConflict, errors.New("the orchestrator is not available")))
		return false
	}
	return true
}

type agentInfo struct {
	Mode       orch.Mode `json:"mode"`
	MCPEnabled bool      `json:"mcp_enabled"`
	MCPURL     string    `json:"mcp_url,omitempty"`
	// Program is the path of this brine, for `brine mcp stdio` over SSH.
	Program string `json:"program,omitempty"`
	// SSHUser is the account Brine runs as: who SSH logs in as to reach it.
	SSHUser     string          `json:"ssh_user,omitempty"`
	Pending     int             `json:"pending"`
	DefaultPush map[string]bool `json:"default_push"`
	// Rules holds the projects whose rule is not the default.
	Rules map[string]orch.ProjectRule `json:"rules"`
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	ctx := r.Context()
	info := agentInfo{Mode: s.Orch.Gate.Mode(ctx), MCPEnabled: s.MCPURL != "", MCPURL: s.MCPURL, Program: program(), SSHUser: sshUser(),
		DefaultPush: map[string]bool{}, Rules: map[string]orch.ProjectRule{}}
	if p, err := s.M.Store().Approvals(ctx, store.ApprovalPending, 100); err == nil {
		info.Pending = len(p)
	}
	if ps, err := s.M.Projects(ctx); err == nil {
		for _, p := range ps {
			if v, _, _ := s.M.Store().Setting(ctx, orch.SettingDefaultPush+p.ID); v == "1" {
				info.DefaultPush[p.ID] = true
			}
			if rule := s.Orch.Gate.ProjectRule(ctx, p.ID); !rule.IsDefault() {
				info.Rules[p.ID] = rule
			}
		}
	}
	writeJSON(w, 200, info)
}

func (s *Server) putAgent(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	var req struct {
		Mode orch.Mode `json:"mode"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Orch.Gate.SetMode(r.Context(), req.Mode, who(r)); err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	s.getAgent(w, r)
}

func (s *Server) putDefaultPush(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	var req struct {
		Allow bool `json:"allow"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	ctx := r.Context()
	p, err := s.M.Store().Project(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	v := ""
	if req.Allow {
		v = "1"
	}
	if err := s.M.Store().SetSetting(ctx, orch.SettingDefaultPush+p.ID, v); err != nil {
		writeErr(w, err)
		return
	}
	s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "set_default_push", Target: p.Name, Detail: strconv.FormatBool(req.Allow), Outcome: "ok"})
	s.getAgent(w, r)
}

// putProjectRule sets what the orchestrator may do in one project on its own
// (gate.go enforces it). The gate audits the change.
func (s *Server) putProjectRule(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	var req orch.ProjectRule
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := req.Validate(); err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	ctx := r.Context()
	p, err := s.M.Store().Project(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if p.Name == session.AgentProject {
		writeErr(w, errors.Join(session.ErrBadRequest, errors.New("the Brine agent's own project has no rules")))
		return
	}
	if err := s.Orch.Gate.SetProjectRule(ctx, p.ID, p.Name, req, who(r)); err != nil {
		writeErr(w, err)
		return
	}
	s.getAgent(w, r)
}

func (s *Server) askBrine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CLI string `json:"cli"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
	}
	x, err := s.M.AskBrine(r.Context(), req.CLI)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, x)
}

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	list, err := s.M.Store().Approvals(r.Context(), r.URL.Query().Get("status"), 100)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) decideApproval(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) {
		return
	}
	var req struct {
		Approve bool `json:"approve"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	a, err := s.Orch.Gate.Decide(r.Context(), r.PathValue("id"), req.Approve, who(r))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, errors.Join(session.ErrConflict, errors.New("no pending approval with that id (already decided or expired)")))
		return
	} else if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, a)
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	list, err := s.M.Store().Audit(r.Context(), before, 100)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) takeOver(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	x, err := s.M.SetTakenOver(r.Context(), r.PathValue("id"), req.On)
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.Orch != nil {
		act := map[bool]string{true: "take_over", false: "hand_back"}[req.On]
		s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: act, Target: x.Name, Outcome: "ok"})
	}
	writeJSON(w, 200, map[string]bool{"taken_over": req.On})
}

// publish pushes a session's branch on the user's behalf (no approval: the
// user is the one asking).
func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	if !s.needOrch(w) || s.Orch.Publisher == nil {
		if s.Orch != nil {
			writeErr(w, errors.Join(session.ErrConflict, errors.New("publishing is not available")))
		}
		return
	}
	var req struct {
		To string `json:"to"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
	}
	ctx := r.Context()
	x, err := s.M.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	plan, err := s.Orch.Publisher.Plan(ctx, x, req.To)
	if err != nil {
		writeErr(w, errors.Join(session.ErrBadRequest, err))
		return
	}
	out, err := s.Orch.Publisher.Push(ctx, x, plan)
	outcome := "ok"
	if err != nil {
		outcome = "failed: " + err.Error()
	}
	s.Orch.Gate.Audit(ctx, store.AuditEntry{Actor: who(r), Action: "publish_branch", Target: x.Name, Detail: x.Branch + " → " + plan.To + " on " + plan.Repo, Outcome: outcome})
	if err != nil {
		writeErr(w, errors.Join(session.ErrConflict, err))
		return
	}
	writeJSON(w, 200, map[string]any{"result": out, "plan": plan})
}

// program is the path of the running brine.
func program() string {
	p, err := os.Executable()
	if err != nil {
		return "brine"
	}
	return p
}

// sshUser is the name of the account Brine runs as.
func sshUser() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}

// mcpToken gives the external MCP token to the local CLI only.
func (s *Server) mcpToken(w http.ResponseWriter, r *http.Request) {
	if !fromSocket(r.Context()) || s.Tokens == nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "the MCP token is only given to `brine mcp token` on this computer"})
		return
	}
	tok := s.Tokens.External(r.Context())
	if r.Method == http.MethodPost {
		var err error
		if tok, err = s.Tokens.Rotate(r.Context()); err != nil {
			writeErr(w, err)
			return
		}
		if s.Orch != nil {
			s.Orch.Gate.Audit(r.Context(), store.AuditEntry{Actor: who(r), Action: "rotate_mcp_token", Outcome: "ok"})
		}
	}
	writeJSON(w, 200, map[string]string{"token": tok, "url": s.MCPURL})
}
