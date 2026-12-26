package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/carlosrabelo/zarah/zarah/internal/handoff"
	"github.com/carlosrabelo/zarah/zarah/internal/index"
	"github.com/carlosrabelo/zarah/zarah/internal/memory"
	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

//go:embed templates/*.html static/*.css
var assets embed.FS

const (
	BasePath  = "/zarah"
	MountPath = BasePath + "/"
)

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Options configures the embedded read-only Web console.
type Options struct {
	DataDir  string
	Token    string
	Version  string
	Store    *memory.Store
	Index    *index.Index
	Location *time.Location
	Now      func() time.Time
}

type console struct {
	dataDir string
	version string
	store   *memory.Store
	idx     *index.Index
	loc     *time.Location
	now     func() time.Time
	auth    *sessionAuth
	tmpls   map[string]*template.Template
}

// NewHandler returns an http.Handler serving the read-only console mounted at /zarah/.
func NewHandler(opts Options) (http.Handler, error) {
	if len(opts.Token) == 0 {
		return nil, errors.New("web console requires a non-empty bearer token")
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Location == nil {
		opts.Location = time.Local
	}
	if opts.Store == nil {
		opts.Store = memory.NewStore(opts.DataDir, memory.DefaultCompactionConfig(), 0)
	}

	pageNames := []string{"login", "dashboard", "project", "log", "search", "history"}
	tmpls := make(map[string]*template.Template, len(pageNames))
	for _, name := range pageNames {
		t, err := template.ParseFS(assets, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		tmpls[name] = t
	}

	c := &console{
		dataDir: opts.DataDir,
		version: opts.Version,
		store:   opts.Store,
		idx:     opts.Index,
		loc:     opts.Location,
		now:     opts.Now,
		tmpls:   tmpls,
	}
	c.auth = newSessionAuth(opts.Token, opts.Now, c.renderLogin)

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+BasePath+"/static/style.css", c.handleStyleCSS)
	mux.HandleFunc("GET "+BasePath+"/login", c.auth.handleLoginGet)
	mux.HandleFunc("POST "+BasePath+"/login", c.auth.handleLoginPost)
	mux.HandleFunc("POST "+BasePath+"/logout", c.auth.requireSession(c.auth.handleLogout))
	mux.HandleFunc("GET "+BasePath+"/{$}", c.auth.requireSession(c.handleDashboard))
	mux.HandleFunc("GET "+BasePath+"/projects/{repoID}", c.auth.requireSession(c.handleProject))
	mux.HandleFunc("GET "+BasePath+"/projects/{repoID}/log/{date}", c.auth.requireSession(c.handleLog))
	mux.HandleFunc("GET "+BasePath+"/projects/{repoID}/history/{eventID}", c.auth.requireSession(c.handleHistory))
	mux.HandleFunc("GET "+BasePath+"/search", c.auth.requireSession(c.handleSearch))

	return applySecurityHeaders(rejectTraversal(mux)), nil
}

// rejectTraversal blocks any dot-dot traversal BEFORE http.ServeMux cleans paths.
// Only the path component is inspected so search queries like ?q=v1..v2 remain valid.
func rejectTraversal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.ToLower(r.URL.RawPath)
		path := strings.ToLower(r.URL.Path)
		reqPath := r.RequestURI
		if qIdx := strings.IndexByte(reqPath, '?'); qIdx >= 0 {
			reqPath = reqPath[:qIdx]
		}
		reqPath = strings.ToLower(reqPath)
		if strings.Contains(raw, "..") || strings.Contains(raw, "%2e%2e") ||
			strings.Contains(path, "..") || strings.Contains(path, "%2e%2e") ||
			strings.Contains(reqPath, "..") || strings.Contains(reqPath, "%2e%2e") {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c *console) renderPage(w http.ResponseWriter, status int, name string, data any) {
	t, ok := c.tmpls[name]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		http.Error(w, "template render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (c *console) timezoneLabel() string {
	return locationLabel(c.loc, c.now())
}

func (c *console) renderLogin(w http.ResponseWriter, status int, errMsg string) {
	c.renderPage(w, status, "login", struct {
		Title         string
		ShowNav       bool
		ActiveNav     string
		Version       string
		TimezoneLabel string
		Error         string
	}{
		Title:         "Sign in",
		ShowNav:       false,
		ActiveNav:     "",
		Version:       c.version,
		TimezoneLabel: c.timezoneLabel(),
		Error:         errMsg,
	})
}

func (c *console) handleStyleCSS(w http.ResponseWriter, r *http.Request) {
	data, err := assets.ReadFile("static/style.css")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

type projectSummary struct {
	RepoID           string
	IsGlobal         bool
	Revision         uint64
	TokenEstimate    int
	TokenBudget      int
	UpdatedAt        string
	Updated          formattedTime
	HasActiveHandoff bool
}

func (c *console) activeHandoff(repoID string) *handoff.HandoffDoc {
	doc, ok, err := handoff.Load(c.store, repoID)
	if err != nil || !ok || doc.Consumed {
		return nil
	}
	exp, err := time.Parse(time.RFC3339, doc.ExpiresAt)
	if err != nil || c.now().UTC().After(exp) {
		return nil
	}
	return &doc
}

func (c *console) handleDashboard(w http.ResponseWriter, r *http.Request) {
	var projects []projectSummary
	entries, err := os.ReadDir(filepath.Join(c.dataDir, "projects"))
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() || !projectid.IsValidRepoID(e.Name()) {
				continue
			}
			repoID := e.Name()
			active := c.activeHandoff(repoID) != nil
			doc, ok, lErr := c.store.LoadState(repoID)
			if (lErr != nil || !ok) && !active {
				continue
			}
			ps := projectSummary{
				RepoID:           repoID,
				IsGlobal:         repoID == projectid.GlobalRepoID,
				HasActiveHandoff: active,
			}
			if lErr == nil && ok {
				ps.Revision = doc.Frontmatter.Revision
				ps.TokenEstimate = doc.Frontmatter.TokenEstimate
				ps.TokenBudget = doc.Frontmatter.TokenBudget
				ps.UpdatedAt = doc.Frontmatter.UpdatedAt
				ps.Updated = formatRFC3339(doc.Frontmatter.UpdatedAt, c.loc, false)
			} else {
				ps.Updated = formattedTime{Display: "—"}
			}
			projects = append(projects, ps)
		}
	}

	sort.Slice(projects, func(i, j int) bool {
		if projects[i].IsGlobal != projects[j].IsGlobal {
			return projects[i].IsGlobal
		}
		if projects[i].UpdatedAt != projects[j].UpdatedAt {
			return projects[i].UpdatedAt > projects[j].UpdatedAt
		}
		return projects[i].RepoID < projects[j].RepoID
	})

	indexed := 0
	if c.idx != nil {
		if n, iErr := c.idx.EventCount(r.Context()); iErr == nil {
			indexed = n
		}
	}

	c.renderPage(w, http.StatusOK, "dashboard", struct {
		Title         string
		ShowNav       bool
		ActiveNav     string
		TimezoneLabel string
		Projects      []projectSummary
		IndexedEvents int
		Version       string
	}{
		Title:         "Projects",
		ShowNav:       true,
		ActiveNav:     "projects",
		TimezoneLabel: c.timezoneLabel(),
		Projects:      projects,
		IndexedEvents: indexed,
		Version:       c.version,
	})
}

func (c *console) listLogDates(repoID string) []string {
	entries, err := os.ReadDir(c.store.LogDir(repoID))
	if err != nil {
		return nil
	}
	var dates []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		d := strings.TrimSuffix(e.Name(), ".md")
		if datePattern.MatchString(d) {
			dates = append(dates, d)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates
}

type handoffView struct {
	FromAgent     string
	Summary       string
	NextStep      string
	Branch        string
	ModifiedFiles []string
	Created       formattedTime
	Expires       formattedTime
}

type stateItemView struct {
	ID         string
	Type       string
	TypeClass  string
	Content    string
	Tags       []string
	Timestamp  formattedTime
	Expires    formattedTime
	HasExpires bool
}

func (c *console) buildStateItems(items []memory.StateItem, forceType string) []stateItemView {
	if len(items) == 0 {
		return nil
	}
	out := make([]stateItemView, 0, len(items))
	for _, it := range items {
		label := string(it.Type)
		if forceType != "" {
			label = forceType
		}
		hasExp := strings.TrimSpace(it.ExpiresAt) != ""
		out = append(out, stateItemView{
			ID:         it.ID,
			Type:       label,
			TypeClass:  badgeClass(label),
			Content:    it.Content,
			Tags:       it.Tags,
			Timestamp:  formatRFC3339(it.Timestamp, c.loc, false),
			Expires:    formatRFC3339(it.ExpiresAt, c.loc, false),
			HasExpires: hasExp,
		})
	}
	return out
}

func (c *console) handleProject(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		http.Error(w, "invalid repo_id", http.StatusBadRequest)
		return
	}
	active := c.activeHandoff(repoID)
	doc, ok, err := c.store.LoadState(repoID)
	if err != nil {
		http.Error(w, "failed to read project state", http.StatusInternalServerError)
		return
	}
	if !ok && active == nil {
		http.NotFound(w, r)
		return
	}
	if !ok {
		doc.Frontmatter.RepoID = repoID
		if repoID == projectid.GlobalRepoID {
			doc.Frontmatter.TokenBudget = 500
		} else {
			doc.Frontmatter.TokenBudget = 1500
		}
	}

	var hv *handoffView
	if active != nil {
		hv = &handoffView{
			FromAgent:     active.FromAgent,
			Summary:       active.Summary,
			NextStep:      active.NextStep,
			Branch:        active.Branch,
			ModifiedFiles: active.ModifiedFiles,
			Created:       formatRFC3339(active.CreatedAt, c.loc, false),
			Expires:       formatRFC3339(active.ExpiresAt, c.loc, false),
		}
	}

	c.renderPage(w, http.StatusOK, "project", struct {
		Title          string
		ShowNav        bool
		ActiveNav      string
		Version        string
		TimezoneLabel  string
		RepoID         string
		Doc            memory.StateDoc
		Updated        formattedTime
		ActiveHandoff  *handoffView
		Decisions      []stateItemView
		CurrentAndNext []stateItemView
		DeadEnds       []stateItemView
		LogDates       []string
	}{
		Title:          repoID,
		ShowNav:        true,
		ActiveNav:      "projects",
		Version:        c.version,
		TimezoneLabel:  c.timezoneLabel(),
		RepoID:         repoID,
		Doc:            doc,
		Updated:        formatRFC3339(doc.Frontmatter.UpdatedAt, c.loc, false),
		ActiveHandoff:  hv,
		Decisions:      c.buildStateItems(doc.Decisions, ""),
		CurrentAndNext: c.buildStateItems(doc.CurrentAndNext, ""),
		DeadEnds:       c.buildStateItems(doc.DeadEnds, "FAILED"),
		LogDates:       c.listLogDates(repoID),
	})
}

type logEventRow struct {
	ID        string
	Timestamp formattedTime
	Type      memory.EventType
	TypeClass string
	Content   string
	Tags      []string
	MachineID string
}

type historyNodeRow struct {
	ID          string
	Timestamp   formattedTime
	Type        memory.EventType
	TypeClass   string
	Status      string
	StatusClass string
	Content     string
	Tags        []string
	Supersedes  string
	MachineID   string
	IsTarget    bool
}

type searchHitView struct {
	EventID    string
	RepoID     string
	Type       memory.EventType
	TypeClass  string
	SourceKind string
	Tags       []string
	Snippet    string
	Timestamp  formattedTime
}

func (c *console) handleLog(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		http.Error(w, "invalid repo_id", http.StatusBadRequest)
		return
	}
	date := r.PathValue("date")
	if !datePattern.MatchString(date) {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		http.Error(w, "invalid date", http.StatusBadRequest)
		return
	}

	path := filepath.Join(c.store.LogDir(repoID), date+".md")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to read log", http.StatusInternalServerError)
		return
	}
	events, err := memory.ParseLogFile(raw, repoID)
	if err != nil {
		http.Error(w, "corrupt log file", http.StatusInternalServerError)
		return
	}

	rows := make([]logEventRow, 0, len(events))
	for _, ev := range events {
		rows = append(rows, logEventRow{
			ID:        ev.ID.String(),
			Timestamp: formatTimeValue(ev.Timestamp, c.loc, true),
			Type:      ev.Type,
			TypeClass: badgeClass(string(ev.Type)),
			Content:   ev.Content,
			Tags:      ev.Tags,
			MachineID: ev.MachineID,
		})
	}

	c.renderPage(w, http.StatusOK, "log", struct {
		Title         string
		ShowNav       bool
		ActiveNav     string
		Version       string
		TimezoneLabel string
		RepoID        string
		Date          string
		Events        []logEventRow
	}{
		Title:         repoID + " " + date,
		ShowNav:       true,
		ActiveNav:     "projects",
		Version:       c.version,
		TimezoneLabel: c.timezoneLabel(),
		RepoID:        repoID,
		Date:          date,
		Events:        rows,
	})
}

func (c *console) handleHistory(w http.ResponseWriter, r *http.Request) {
	repoID := r.PathValue("repoID")
	if !projectid.IsValidRepoID(repoID) {
		http.Error(w, "invalid repo_id", http.StatusBadRequest)
		return
	}
	eventID := r.PathValue("eventID")
	if _, err := uuidv7.Parse(eventID); err != nil {
		http.Error(w, "invalid event_id", http.StatusBadRequest)
		return
	}

	chain, err := c.store.EventHistory(repoID, eventID)
	if err != nil {
		var nfErr *memory.NotFoundError
		if errors.As(err, &nfErr) {
			http.NotFound(w, r)
			return
		}
		var valErr *memory.ValidationError
		if errors.As(err, &valErr) {
			http.Error(w, valErr.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "failed to load history", http.StatusInternalServerError)
		return
	}

	rows := make([]historyNodeRow, 0, len(chain.Nodes))
	for _, node := range chain.Nodes {
		id := node.Event.ID.String()
		rows = append(rows, historyNodeRow{
			ID:          id,
			Timestamp:   formatTimeValue(node.Event.Timestamp, c.loc, true),
			Type:        node.Event.Type,
			TypeClass:   badgeClass(string(node.Event.Type)),
			Status:      node.Status,
			StatusClass: badgeClass(node.Status),
			Content:     node.Event.Content,
			Tags:        node.Event.Tags,
			Supersedes:  node.Event.Supersedes,
			MachineID:   node.Event.MachineID,
			IsTarget:    id == chain.Target,
		})
	}

	c.renderPage(w, http.StatusOK, "history", struct {
		Title         string
		ShowNav       bool
		ActiveNav     string
		Version       string
		TimezoneLabel string
		RepoID        string
		TargetID      string
		Nodes         []historyNodeRow
	}{
		Title:         repoID + " history",
		ShowNav:       true,
		ActiveNav:     "projects",
		Version:       c.version,
		TimezoneLabel: c.timezoneLabel(),
		RepoID:        repoID,
		TargetID:      chain.Target,
		Nodes:         rows,
	})
}

func parseWebSearchBound(field, raw string, endOfDay bool) (time.Time, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false, nil
	}
	if datePattern.MatchString(trimmed) {
		t, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("invalid %s", field)
		}
		if endOfDay {
			return time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, time.UTC), true, nil
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true, nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC(), true, nil
	}
	return time.Time{}, false, fmt.Errorf("invalid %s", field)
}

func (c *console) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	typeRaw := strings.TrimSpace(r.URL.Query().Get("type"))
	rawTagParams := r.URL.Query()["tag"]
	tagDisplay := strings.TrimSpace(strings.Join(rawTagParams, ","))
	since := strings.TrimSpace(r.URL.Query().Get("since"))
	until := strings.TrimSpace(r.URL.Query().Get("until"))

	if repo != "" && !projectid.IsValidRepoID(repo) {
		http.Error(w, "invalid repo_id", http.StatusBadRequest)
		return
	}
	var types []memory.EventType
	if typeRaw != "" {
		t, err := memory.ParseEventType(typeRaw)
		if err != nil {
			http.Error(w, "invalid event type", http.StatusBadRequest)
			return
		}
		types = []memory.EventType{t}
	}

	var tags []string
	if tagDisplay != "" {
		var rawTags []string
		for _, param := range rawTagParams {
			for _, part := range strings.Split(param, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					rawTags = append(rawTags, trimmed)
				}
			}
		}
		var err error
		tags, err = memory.NormalizeTags(rawTags)
		if err != nil {
			http.Error(w, "invalid tag", http.StatusBadRequest)
			return
		}
	}

	sinceTime, hasSince, err := parseWebSearchBound("since", since, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	untilTime, hasUntil, err := parseWebSearchBound("until", until, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if hasSince && hasUntil && sinceTime.After(untilTime) {
		http.Error(w, "invalid time range: since is after until", http.StatusBadRequest)
		return
	}

	var hits []index.SearchHit
	searched := q != ""
	if searched && c.idx != nil {
		var sErr error
		hits, sErr = c.idx.Search(r.Context(), index.SearchRequest{
			Query:  q,
			RepoID: repo,
			Types:  types,
			Tags:   tags,
			Since:  since,
			Until:  until,
			Limit:  25,
			Now:    c.now(),
		})
		if sErr != nil {
			var valErr *memory.ValidationError
			if errors.As(sErr, &valErr) {
				http.Error(w, valErr.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, "search failed", http.StatusInternalServerError)
			return
		}
	}

	var hitViews []searchHitView
	if len(hits) > 0 {
		hitViews = make([]searchHitView, 0, len(hits))
		for _, h := range hits {
			hitViews = append(hitViews, searchHitView{
				EventID:    h.EventID,
				RepoID:     h.RepoID,
				Type:       h.Type,
				TypeClass:  badgeClass(string(h.Type)),
				SourceKind: h.SourceKind,
				Tags:       h.Tags,
				Snippet:    h.Snippet,
				Timestamp:  formatRFC3339(h.Timestamp, c.loc, false),
			})
		}
	}

	c.renderPage(w, http.StatusOK, "search", struct {
		Title         string
		ShowNav       bool
		ActiveNav     string
		Version       string
		TimezoneLabel string
		Query         string
		Repo          string
		Type          string
		Tag           string
		Since         string
		Until         string
		Searched      bool
		Hits          []searchHitView
	}{
		Title:         "Search",
		ShowNav:       true,
		ActiveNav:     "search",
		Version:       c.version,
		TimezoneLabel: c.timezoneLabel(),
		Query:         q,
		Repo:          repo,
		Type:          typeRaw,
		Tag:           tagDisplay,
		Since:         since,
		Until:         until,
		Searched:      searched,
		Hits:          hitViews,
	})
}
