package memory

import (
	"fmt"
	"sort"
	"strings"

	"github.com/carlosrabelo/zarah/zarah/internal/projectid"
	"github.com/carlosrabelo/zarah/zarah/internal/uuidv7"
)

// NotFoundError indicates that a requested event or resource does not exist.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

// HistoryNode pairs an immutable log event with its derived lifecycle status.
type HistoryNode struct {
	Event  Event  `json:"event"`
	Status string `json:"status"` // "active", "superseded", "retracted", or "archived"
}

// HistoryChain represents the connected supersession/retraction chain containing Target.
type HistoryChain struct {
	RepoID string        `json:"repo_id"`
	Target string        `json:"target_id"`
	Nodes  []HistoryNode `json:"nodes"` // ordered oldest -> newest by uuidv7.Compare
}

// EventHistory loads daily logs and current state.md for repoID and returns the
// connected component of Supersedes edges containing eventID, ordered oldest to
// newest by UUIDv7.
func (s *Store) EventHistory(repoID, eventID string) (HistoryChain, error) {
	if !projectid.IsValidRepoID(repoID) {
		return HistoryChain{}, validationErrf("invalid repo_id %q", repoID)
	}
	targetID := strings.TrimSpace(eventID)
	if _, err := uuidv7.Parse(targetID); err != nil {
		return HistoryChain{}, validationErrf("invalid event_id %q", eventID)
	}

	events, err := s.LoadAllEvents(repoID)
	if err != nil {
		return HistoryChain{}, err
	}

	byID := make(map[string]Event, len(events))
	retractedTargets := make(map[string]bool)
	supersededTargets := make(map[string]bool)
	for _, ev := range events {
		id := ev.ID.String()
		byID[id] = ev
		if ev.Supersedes != "" {
			if ev.Type == EventRetract {
				retractedTargets[ev.Supersedes] = true
			} else {
				supersededTargets[ev.Supersedes] = true
			}
		}
	}

	if _, ok := byID[targetID]; !ok {
		return HistoryChain{}, &NotFoundError{
			Message: fmt.Sprintf("event %s not found in %s", targetID, repoID),
		}
	}

	adj := make(map[string][]string)
	for id, ev := range byID {
		if ev.Supersedes == "" {
			continue
		}
		if _, exists := byID[ev.Supersedes]; !exists {
			continue
		}
		adj[id] = append(adj[id], ev.Supersedes)
		adj[ev.Supersedes] = append(adj[ev.Supersedes], id)
	}

	visited := map[string]bool{targetID: true}
	queue := []string{targetID}
	component := make([]Event, 0, 4)
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		component = append(component, byID[curr])
		for _, next := range adj[curr] {
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}

	doc, exists, err := s.LoadState(repoID)
	if err != nil {
		return HistoryChain{}, err
	}
	activeIDs := make(map[string]bool)
	if exists {
		for _, item := range doc.Decisions {
			activeIDs[item.ID] = true
		}
		for _, item := range doc.CurrentAndNext {
			activeIDs[item.ID] = true
		}
		for _, item := range doc.DeadEnds {
			activeIDs[item.ID] = true
		}
	}

	sort.Slice(component, func(i, j int) bool {
		return uuidv7.Compare(component[i].ID, component[j].ID) < 0
	})

	nodes := make([]HistoryNode, 0, len(component))
	for _, ev := range component {
		id := ev.ID.String()
		status := "archived"
		switch {
		case ev.Type == EventRetract || retractedTargets[id]:
			status = "retracted"
		case supersededTargets[id]:
			status = "superseded"
		case activeIDs[id]:
			status = "active"
		}
		nodes = append(nodes, HistoryNode{Event: ev, Status: status})
	}

	return HistoryChain{
		RepoID: repoID,
		Target: targetID,
		Nodes:  nodes,
	}, nil
}
