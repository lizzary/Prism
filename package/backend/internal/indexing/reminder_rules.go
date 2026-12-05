package indexing

import (
	"time"

	"prism/internal/settings"
)

type ruleDecision struct {
	level      int
	rule       string
	background bool
	ageDue     bool
}

func backlogLevel(waiting, threshold int) int {
	return waiting / max(5, threshold)
}

// A gallery without a completed index is already due when its first files arrive.
func decideRules(auto settings.Automatic, waiting, previousLevel int, rebase, busy bool, now time.Time, lastIndex, lastAge *time.Time) ruleDecision {
	backlog := auto.On && auto.Backlog.On && waiting >= auto.Backlog.Count
	age := auto.On && auto.Age.On && waiting > 0 &&
		(lastIndex == nil || now.Sub(*lastIndex) > time.Duration(auto.Age.Hours)*time.Hour)
	d := ruleDecision{
		level:      backlogLevel(waiting, auto.Backlog.Count),
		background: !busy && (backlog && auto.Backlog.Background || age && auto.Age.Background),
		ageDue:     age && auto.Age.Remind && (lastAge == nil || now.Sub(*lastAge) >= 24*time.Hour),
	}
	switch {
	case backlog && auto.Backlog.Remind && !rebase && d.level > previousLevel:
		d.rule = "backlog"
	case d.ageDue:
		d.rule = "age"
	}
	return d
}

func elapsedHours(now time.Time, last *time.Time) *int {
	if last == nil {
		return nil
	}
	h := max(0, int(now.Sub(*last)/time.Hour))
	return &h
}
