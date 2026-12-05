package httpapi

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"time"

	"prism/internal/access"
)

func (s *server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		return
	}

	sub := s.bus.Subscribe()
	defer sub.Close()
	control := http.NewResponseController(w)
	// A stalled client may not hold an SSE goroutine indefinitely.
	flush := func(write func() error) error {
		_ = control.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := write(); err != nil {
			return err
		}
		if err := control.Flush(); err != nil {
			return err
		}
		_ = control.SetWriteDeadline(time.Time{})
		return nil
	}
	revoked := false
	deliver := func() error {
		return flush(func() error {
			batch := sub.Drain()
			if !s.sessionAllowed(r) {
				revoked = true
				data, err := json.Marshal(access.LockedStatus())
				if err != nil {
					return err
				}
				_, err = fmt.Fprintf(w, "event: access\ndata: %s\n\n", data)
				return err
			}
			for _, event := range batch {
				data, err := json.Marshal(event.Value, json.FormatNilSliceAsNull(true))
				if err != nil {
					return fmt.Errorf("encode %s event: %w", event.Topic, err)
				}
				if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Topic, data); err != nil {
					return err
				}
			}
			return nil
		})
	}
	err := deliver()
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for err == nil && !revoked {
		select {
		case <-s.stopping:
			return
		case <-r.Context().Done():
			return
		case <-sub.Ready():
			err = deliver()
		case <-heartbeat.C:
			err = flush(func() error { _, err := fmt.Fprint(w, ": heartbeat\n\n"); return err })
		}
	}
	s.log.Debug("event stream closed", "error", err)
}
