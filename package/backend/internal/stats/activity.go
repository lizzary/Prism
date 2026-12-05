package stats

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"prism/internal/gallery"
	"prism/internal/library"
	"prism/internal/stats/activity"
)

type DayRecord struct {
	Day     string `json:"day"`
	Seconds int    `json:"seconds"`
	Opened  int    `json:"opened"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
}

func (r *DayRecord) fields() []any {
	return []any{&r.Day, &r.Seconds, &r.Opened, &r.Added, &r.Removed, &r.Files, &r.Bytes}
}

const recordCols = "day,seconds,opened,added,removed,files,bytes"

func Backfill(ctx context.Context, s *library.Session) error {
	return s.Store.Write(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM activity_days)").Scan(&exists); err != nil || exists {
			return err
		}
		// Truncate the fractional seconds before converting to a civil date so that
		// SQLite never rounds the last nanosecond of a day into the following day.
		_, err := tx.ExecContext(ctx, `WITH imports AS (SELECT date(substr(imported_at,1,19),'localtime') day,
 count(*) n,sum(size) b FROM files GROUP BY day)
 INSERT INTO activity_days(day,added,files,bytes)
 SELECT day,n,sum(n) OVER (ORDER BY day),sum(b) OVER (ORDER BY day) FROM imports WHERE day IS NOT NULL`)
		return err
	})
}

func (s *Service) Present(ctx context.Context, elapsed float64) error {
	seconds := int(math.Round(min(90, max(0, elapsed))))
	if seconds == 0 {
		return nil
	}
	return s.session.Store.Write(ctx, func(tx *sql.Tx) error {
		return activity.Delta(ctx, tx, s.now(), activity.Change{Seconds: seconds}, 0, 0)
	})
}

type Streak struct {
	Current    int     `json:"current"`
	Longest    int     `json:"longest"`
	LongestEnd *string `json:"longestEnd"`
}

func streaks(days []DayRecord) Streak {
	var s Streak
	run := 0
	for i, d := range days {
		if d.Seconds >= 60 {
			run++
			if run > s.Longest {
				s.Longest = run
				s.LongestEnd = &days[i].Day
			}
		} else if i != len(days)-1 {
			run = 0
		}
	}
	s.Current = run
	return s
}

func snapshots(ctx context.Context, tx *sql.Tx, day string) ([]object, error) {
	out := []object{}
	q := "SELECT id,name,created_at FROM snapshots WHERE hidden=0"
	args := []any{}
	if day != "" {
		q += " AND date(substr(created_at,1,19),'localtime')=?"
		args = append(args, day)
	}
	err := each(ctx, tx, q+" ORDER BY rtrim(created_at,'Z'),id", args, func(rows *sql.Rows) error {
		var id, at string
		var name *string
		if err := rows.Scan(&id, &name, &at); err != nil {
			return err
		}
		out = append(out, object{"id": id, "at": localTimestamp(at), "name": name})
		return nil
	})
	return out, err
}

func localTimestamp(value string) string {
	when, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return when.Local().Format(time.RFC3339Nano)
}

func (s *Service) Activity(ctx context.Context) (any, error) {
	today := s.now().Local().Format(time.DateOnly)
	var out object
	err := s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		records := map[string]DayRecord{}
		first := today
		err := each(ctx, tx, "SELECT "+recordCols+" FROM activity_days WHERE day<=? ORDER BY day", []any{today}, func(rows *sql.Rows) error {
			var r DayRecord
			if err := rows.Scan(r.fields()...); err != nil {
				return err
			}
			records[r.Day] = r
			first = min(first, r.Day)
			return nil
		})
		if err != nil {
			return err
		}
		d, err := time.Parse(time.DateOnly, first)
		if err != nil {
			return err
		}
		days := []DayRecord{}
		var carry DayRecord
		for day := first; day <= today; {
			if err := ctx.Err(); err != nil {
				return err
			}
			r, ok := records[day]
			if !ok {
				r = DayRecord{Day: day, Files: carry.Files, Bytes: carry.Bytes}
			}
			days = append(days, r)
			carry = r
			if day == today {
				break
			}
			d = d.AddDate(0, 0, 1)
			day = d.Format(time.DateOnly)
		}
		snaps, err := snapshots(ctx, tx, "")
		out = object{"first": first, "today": today, "days": days, "streak": streaks(days), "snapshots": snaps}
		return err
	})
	return out, err
}

func recordAt(ctx context.Context, tx *sql.Tx, day string) (DayRecord, error) {
	var r DayRecord
	err := tx.QueryRowContext(ctx, "SELECT "+recordCols+" FROM activity_days WHERE day<=? ORDER BY day DESC LIMIT 1", day).Scan(r.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if r.Day != day {
		r = DayRecord{Day: day, Files: r.Files, Bytes: r.Bytes}
	}
	return r, err
}
func (s *Service) Day(ctx context.Context, day string) (any, error) {
	date, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	if err != nil {
		return nil, err
	}
	var out object
	err = s.session.Store.Read(ctx, func(tx *sql.Tx) error {
		rec, err := recordAt(ctx, tx, day)
		if err != nil {
			return err
		}
		// Stored timestamps are UTC with optional fractional seconds. A prefix
		// through the seconds includes both encodings at the lower bound.
		begin, end := date.UTC().Format("2006-01-02T15:04:05"), date.AddDate(0, 0, 1).UTC().Format("2006-01-02T15:04:05")
		groups := []object{}
		kept := 0
		q := `SELECT g.id,g.name,count(*),sum(f.size) FROM groups g JOIN files f ON g.id=f.group_id
 WHERE f.imported_at>=? AND f.imported_at<? GROUP BY g.id ORDER BY g.position,g.id`
		err = each(ctx, tx, q, []any{begin, end}, func(r *sql.Rows) error {
			var id, name string
			var n int
			var bytes int64
			if err := r.Scan(&id, &name, &n, &bytes); err != nil {
				return err
			}
			cover, err := gallery.FirstCover(ctx, tx, id)
			if err != nil {
				return err
			}
			refs := []gallery.FileRef{}
			err = each(ctx, tx, "SELECT "+gallery.FileRefColumns+" FROM files f WHERE group_id=? AND imported_at>=? AND imported_at<? ORDER BY rtrim(imported_at,'Z') DESC,id DESC LIMIT 12", []any{id, begin, end}, func(r *sql.Rows) error {
				var f gallery.FileRef
				if err := r.Scan(f.ScanArgs()...); err != nil {
					return err
				}
				refs = append(refs, f)
				return nil
			})
			groups = append(groups, object{"id": id, "name": name, "count": n, "bytes": bytes, "files": refs, "cover": cover})
			kept += n
			return err
		})
		if err != nil {
			return err
		}
		snaps, err := snapshots(ctx, tx, day)
		out = object{"day": day, "record": rec, "groups": groups, "kept": kept, "snapshots": snaps}
		return err
	})
	return out, err
}
