package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/jcwearn/job-track/internal/score"
	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/track"
	"github.com/jcwearn/job-track/internal/ui"
)

func (s *Server) page(title, nav string) ui.Page {
	return ui.Page{Title: title, Nav: nav, Now: time.Now()}
}

// render writes a component, and turns a render failure into a 500 rather than
// a half-written page.
func (s *Server) render(w http.ResponseWriter, r *http.Request, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := c.Render(r.Context(), w); err != nil {
		s.log.Error("render", "path", r.URL.Path, "error", err)
	}
}

// fail logs and writes an error page. ErrNotFound is a 404 and everything else
// is a 500, because the handlers below never produce a 400 they have not
// already handled themselves.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.log.Error("handler", "path", r.URL.Path, "error", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// ---- board ----

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	grouped, err := s.store.Board(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts, err := s.store.CountsByStatus(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tasks, err := s.store.OpenTasks(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	cols := make([]ui.Column, 0, len(track.ActiveStatuses()))
	for _, st := range track.ActiveStatuses() {
		cols = append(cols, ui.Column{Status: st, Leads: grouped[st]})
	}

	s.render(w, r, ui.Board(ui.BoardData{
		Page:    s.page("Board", "board"),
		Columns: cols,
		Tasks:   tasks,
		Counts:  counts,
	}))
}

// ---- leads ----

func (s *Server) handleLeadList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ui.Filter{
		Status:          q.Get("status"),
		WorkMode:        q.Get("mode"),
		Source:          q.Get("source"),
		Grade:           strings.ToUpper(strings.TrimSpace(q.Get("grade"))),
		Search:          strings.TrimSpace(q.Get("q")),
		IncludeTerminal: q.Get("terminal") == "1",
	}

	leads, err := s.store.ListLeads(r.Context(), store.LeadFilter{
		Status:          track.Status(f.Status),
		WorkMode:        track.WorkMode(f.WorkMode),
		Source:          track.Source(f.Source),
		Grade:           f.Grade,
		Search:          f.Search,
		IncludeTerminal: f.IncludeTerminal,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}

	s.render(w, r, ui.Leads(ui.ListData{
		Page:   s.page("Leads", "leads"),
		Leads:  leads,
		Filter: f,
	}))
}

func (s *Server) handleLeadNew(w http.ResponseWriter, r *http.Request) {
	contacts, err := s.store.ListContacts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.Form(ui.FormData{
		Page:     s.page("Add a lead", "leads"),
		Lead:     track.Lead{Status: track.StatusNew, WorkMode: track.ModeUnknown, Source: track.SourceManual},
		Contacts: contacts,
		IsNew:    true,
	}))
}

func (s *Server) handleLeadCreate(w http.ResponseWriter, r *http.Request) {
	lead, errs, err := s.leadFromForm(r, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(errs) > 0 {
		s.renderFormErrors(w, r, lead, errs, true)
		return
	}

	created, err := s.store.CreateLead(r.Context(), lead)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			s.renderFormErrors(w, r, lead,
				map[string]string{"company": "A lead for this company and role is already tracked."}, true)
			return
		}
		s.fail(w, r, err)
		return
	}

	http.Redirect(w, r, "/leads/"+created.ID, http.StatusSeeOther)
}

func (s *Server) handleLeadDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")

	lead, err := s.store.GetLead(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	timeline, err := s.store.Timeline(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tasks, err := s.store.TasksForLead(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	s.render(w, r, ui.Lead(ui.LeadData{
		Page:     s.page(lead.Company, "leads"),
		Lead:     lead,
		Timeline: timeline,
		Tasks:    tasks,
	}))
}

func (s *Server) handleLeadEdit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lead, err := s.store.GetLead(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	contacts, err := s.store.ListContacts(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.Form(ui.FormData{
		Page:     s.page("Edit "+lead.Company, "leads"),
		Lead:     lead,
		Contacts: contacts,
	}))
}

func (s *Server) handleLeadUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	lead, errs, err := s.leadFromForm(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(errs) > 0 {
		s.renderFormErrors(w, r, lead, errs, false)
		return
	}

	if _, err := s.store.UpdateLead(r.Context(), lead); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			s.renderFormErrors(w, r, lead,
				map[string]string{"company": "Another lead already has this company and role."}, false)
			return
		}
		s.fail(w, r, err)
		return
	}

	http.Redirect(w, r, "/leads/"+id, http.StatusSeeOther)
}

func (s *Server) handleLeadDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteLead(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	// htmx follows this header rather than swapping the response body, which
	// is what makes a delete from the detail page land back on the board.
	w.Header().Set("HX-Redirect", "/")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLeadStatus(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	to := track.Status(r.PostFormValue("status"))
	if !to.Valid() {
		http.Error(w, "unknown status", http.StatusBadRequest)
		return
	}

	id := r.PathValue("id")
	if _, err := s.store.SetStatus(r.Context(), id, to); err != nil {
		s.fail(w, r, err)
		return
	}

	w.Header().Set("HX-Redirect", "/leads/"+id)
	w.WriteHeader(http.StatusNoContent)
}

// ---- activity ----

func (s *Server) handleActivityCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	id := r.PathValue("id")
	a := track.Activity{
		LeadID: id,
		Kind:   track.ActivityKind(r.PostFormValue("kind")),
		Body:   strings.TrimSpace(r.PostFormValue("body")),
	}
	if d, ok := parseDate(r.PostFormValue("occurred_on")); ok {
		a.OccurredAt = d
	}

	if _, err := s.store.AddActivity(r.Context(), a); err != nil {
		s.fail(w, r, err)
		return
	}

	timeline, err := s.store.Timeline(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.Timeline(timeline, time.Now()))
}

// ---- contacts ----

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request) {
	contacts, err := s.store.ListContacts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.Contacts(s.page("Contacts", "contacts"), contacts))
}

// ---- settings ----

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.Criteria(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.Settings(ui.SettingsData{
		Page:     s.page("Criteria", "settings"),
		Criteria: c,
		Saved:    r.URL.Query().Get("saved") == "1",
		Regraded: r.URL.Query().Get("regraded"),
	}))
}

func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	c := track.Criteria{
		// An empty box means "apply no floor", which is a nil pointer rather
		// than a floor of zero -- the same distinction the lead form makes.
		CompFloor:            parseMoney(r.PostFormValue("comp_floor")),
		Currency:             r.PostFormValue("currency"),
		PreferredCities:      splitStack(r.PostFormValue("preferred_cities")),
		RemoteOK:             r.PostFormValue("remote_ok") == "1",
		ExcludeDistantOnsite: r.PostFormValue("exclude_distant_onsite") == "1",
		ExcludeTitles:        splitStack(r.PostFormValue("exclude_titles")),
		PreferredStack:       splitStack(r.PostFormValue("preferred_stack")),
		PreferredCompanies:   splitStack(r.PostFormValue("preferred_companies")),
	}

	if _, err := s.store.SaveCriteria(r.Context(), c); err != nil {
		s.fail(w, r, err)
		return
	}

	// Regrade immediately. Criteria that change without the board changing
	// leave every grade computed under a rubric nobody uses any more, which is
	// worse than no grade: it is a wrong answer wearing the right badge.
	n, err := score.RescoreAll(r.Context(), s.store)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.Info("criteria saved", "leads_regraded", n)

	// Redirect rather than re-render, so a refresh does not resubmit.
	http.Redirect(w, r, fmt.Sprintf("/settings?saved=1&regraded=%d", n), http.StatusSeeOther)
}

func (s *Server) handleRescore(w http.ResponseWriter, r *http.Request) {
	n, err := score.RescoreAll(r.Context(), s.store)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("HX-Redirect", fmt.Sprintf("/settings?saved=1&regraded=%d", n))
	w.WriteHeader(http.StatusNoContent)
}

// ---- tasks ----

func (s *Server) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	title := strings.TrimSpace(r.PostFormValue("title"))
	if title == "" {
		http.Error(w, "a task needs a title", http.StatusBadRequest)
		return
	}

	t := track.Task{Title: title}
	if v := strings.TrimSpace(r.PostFormValue("lead_id")); v != "" {
		t.LeadID = &v
	}
	if d, ok := parseDate(r.PostFormValue("due_on")); ok {
		t.DueOn = &d
	}

	if _, err := s.store.CreateTask(r.Context(), t); err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderTaskList(w, r, t.LeadID)
}

func (s *Server) handleTaskDone(w http.ResponseWriter, r *http.Request) {
	done, err := s.store.SetTaskDone(r.Context(), r.PathValue("id"), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderTaskList(w, r, done.LeadID)
}

// renderTaskList swaps back whichever list the caller was looking at. A task
// added from a lead page belongs to that lead's panel; one added from the
// dashboard belongs to the global due list.
func (s *Server) renderTaskList(w http.ResponseWriter, r *http.Request, leadID *string) {
	var (
		tasks []track.Task
		err   error
	)
	if leadID != nil && *leadID != "" {
		tasks, err = s.store.TasksForLead(r.Context(), *leadID)
	} else {
		tasks, err = s.store.OpenTasks(r.Context())
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, ui.TaskList(tasks, time.Now()))
}

// ---- form decoding ----

// leadFromForm builds a lead out of a submitted form, and returns per-field
// messages for anything it could not.
//
// Everything optional that is blank stays blank rather than becoming a zero
// value: a salary of nil means "not stated" and a salary of 0 means "they said
// zero", and conflating them is what makes a comp filter useless.
func (s *Server) leadFromForm(r *http.Request, id string) (track.Lead, map[string]string, error) {
	if err := r.ParseForm(); err != nil {
		return track.Lead{}, nil, err
	}

	errs := map[string]string{}
	l := track.Lead{
		ID:           id,
		Company:      strings.TrimSpace(r.PostFormValue("company")),
		Title:        strings.TrimSpace(r.PostFormValue("title")),
		Status:       track.Status(r.PostFormValue("status")),
		WorkMode:     track.WorkMode(r.PostFormValue("work_mode")),
		City:         strings.TrimSpace(r.PostFormValue("city")),
		Source:       track.Source(r.PostFormValue("source")),
		SourceDetail: strings.TrimSpace(r.PostFormValue("source_detail")),
		URL:          strings.TrimSpace(r.PostFormValue("url")),
		Notes:        strings.TrimSpace(r.PostFormValue("notes")),
		Grade:        strings.ToUpper(strings.TrimSpace(r.PostFormValue("grade"))),
		TechStack:    splitStack(r.PostFormValue("tech_stack")),
	}

	if l.Company == "" {
		errs["company"] = "A lead needs a company."
	}

	l.CompMin = parseMoney(r.PostFormValue("comp_min"))
	l.CompMax = parseMoney(r.PostFormValue("comp_max"))
	if l.CompMin != nil && l.CompMax != nil && *l.CompMin > *l.CompMax {
		errs["comp"] = "The minimum is above the maximum."
	}

	if d, ok := parseDate(r.PostFormValue("received_on")); ok {
		l.ReceivedAt = &d
	}

	contactID, err := s.resolveContact(r)
	if err != nil {
		return l, errs, err
	}
	l.ContactID = contactID

	return l, errs, nil
}

// resolveContact picks the contact the form named: an existing one by ID, or a
// new one typed into the three inline fields. Typing a name wins over the
// select, because that is the field you just filled in.
func (s *Server) resolveContact(r *http.Request) (*string, error) {
	name := strings.TrimSpace(r.PostFormValue("contact_name"))
	email := strings.TrimSpace(r.PostFormValue("contact_email"))

	if name == "" && email == "" {
		if id := strings.TrimSpace(r.PostFormValue("contact_id")); id != "" {
			return &id, nil
		}
		return nil, nil
	}

	if name == "" {
		name = email
	}

	c, err := s.store.UpsertContact(r.Context(), track.Contact{
		Name:     name,
		Email:    email,
		Org:      strings.TrimSpace(r.PostFormValue("contact_org")),
		IsAgency: r.PostFormValue("contact_is_agency") == "1",
	})
	if err != nil {
		return nil, err
	}
	return &c.ID, nil
}

func (s *Server) renderFormErrors(w http.ResponseWriter, r *http.Request, l track.Lead, errs map[string]string, isNew bool) {
	contacts, err := s.store.ListContacts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	title := "Edit " + l.Company
	if isNew {
		title = "Add a lead"
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	s.render(w, r, ui.Form(ui.FormData{
		Page:     s.page(title, "leads"),
		Lead:     l,
		Contacts: contacts,
		IsNew:    isNew,
		Errors:   errs,
	}))
}

// parseMoney reads a salary field. Blank means not stated, which is a nil
// pointer rather than a zero.
func parseMoney(v string) *int {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	// Tolerate what a person actually types into a salary box.
	v = strings.NewReplacer("$", "", ",", "", "_", "").Replace(v)
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

// parseDate reads an <input type="date"> value.
//
// The date is interpreted in the server's local zone rather than UTC. The
// container runs on America/New_York and these are human dates -- "the
// assessment closes Friday" -- so a UTC midnight would show as the day before
// all evening.
func parseDate(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	d, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return d, true
}

// splitStack turns the comma-separated stack field into a slice, dropping
// blanks so a trailing comma does not become an empty tag.
func splitStack(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
