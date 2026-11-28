package main

import (
	"strings"
)

// placeTitle names the place shown.
func (a *App) placeTitle() string {
	if strings.HasPrefix(a.selected, "p:") {
		return "Plan"
	}
	switch a.selected {
	case "x:motion":
		return "In motion"
	case "x:board":
		return "Shift board"
	case "x:numbers":
		return "Numbers"
	case "x:team":
		return "Team"
	case "x:wiki":
		return "Wiki"
	case "x:artifacts":
		return "Artifacts"
	case "x:terminal":
		return "Terminal"
	}
	return "Inbox"
}

// nextWaiting opens the next session that waits for the person.
func (a *App) nextWaiting() {
	var waiting []int
	for i := range a.sessions {
		if a.stateOf(&a.sessions[i]) == stateWaiting {
			waiting = append(waiting, a.sessions[i].ID)
		}
	}
	if len(waiting) == 0 {
		a.toast("Nothing waits for you")
		return
	}
	for i, id := range waiting {
		if id == a.current {
			a.open(waiting[(i+1)%len(waiting)])
			return
		}
	}
	a.open(waiting[0])
}
