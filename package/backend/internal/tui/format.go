package tui

import (
	"fmt"
	"strconv"
	"time"
)

// groupDigits writes n with thousands separators: 12408 → 12,408.
func groupDigits[T int | int64](n T) string {
	s := strconv.FormatInt(int64(n), 10)
	neg := false
	if s[0] == '-' {
		neg, s = true, s[1:]
	}
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// bytesText writes a size the way the web app does: 1024-based, one decimal below 100.
func bytesText(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v >= 100 || i == 0 {
		return fmt.Sprintf("%d %s", int64(v+0.5), units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// span writes a duration in two units at most: 2h 14m, 14m, 45s (2 小时 14 分).
func (t *copy) span(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds())
	days, hours, mins := s/86400, s/3600%24, s/60%60
	if t.zh {
		switch {
		case days > 0:
			return fmt.Sprintf("%d 天 %d 小时", days, hours)
		case hours > 0:
			return fmt.Sprintf("%d 小时 %d 分", hours, mins)
		case mins > 0:
			return fmt.Sprintf("%d 分钟", mins)
		}
		return fmt.Sprintf("%d 秒", s)
	}
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	case mins > 0:
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%ds", s)
}

// minutes writes an idle time in whole minutes: 2 min (2 分钟).
func (t *copy) minutes(d time.Duration) string {
	m := int(d.Minutes())
	if t.zh {
		if m < 1 {
			return "不到 1 分钟"
		}
		return fmt.Sprintf("%d 分钟", m)
	}
	if m < 1 {
		return "<1 min"
	}
	return fmt.Sprintf("%d min", m)
}

// ago writes how long ago a moment was: just now, 3 min ago, 14:20 earlier today, then the date.
func (t *copy) ago(at, now time.Time) string {
	d := now.Sub(at)
	switch {
	case d < 45*time.Second:
		return onOff(t.zh, "刚刚", "just now")
	case d < time.Hour:
		m := int(d.Minutes() + 0.5)
		if t.zh {
			return fmt.Sprintf("%d 分钟前", m)
		}
		return fmt.Sprintf("%d min ago", m)
	case sameDay(at, now):
		return at.Format("15:04")
	}
	if t.zh {
		return at.Format("1月2日 15:04")
	}
	return at.Format("Jan 2 15:04")
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// percent is done/total as a whole percentage, never 100 before it is finished.
func percent(done, total int64) int {
	if total <= 0 {
		return 0
	}
	p := int(done * 100 / total)
	if p >= 100 && done < total {
		p = 99
	}
	return min(p, 100)
}
