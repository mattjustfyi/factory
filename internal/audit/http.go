package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// historyTimeout is how long one look-up can take.
const historyTimeout = 10 * time.Second

// Lots serves GET /lots, the IDs of the newest stock lots, so the page can offer
// them: nobody would know the ID of a lot that someone else added.
func (s *Store) Lots() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), historyTimeout)
		defer cancel()
		ids, err := s.newestLots(ctx)
		if err != nil {
			slog.Error("newest lots", "err", err)
			http.Error(w, "couldn't read the audit trail", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ids)
	})
}

// Handler serves GET /history, which only reads: ?id= is the record, from and
// to are times such as 2026-12-29T10:00:00Z, and readings=true includes what
// machines reported.
func (s *Store) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		q := Query{ID: params.Get("id"), Readings: params.Get("readings") == "true"}
		if q.ID == "" || len(q.ID) > maxID || clean(q.ID) != q.ID {
			http.Error(w, "not an ID", http.StatusBadRequest)
			return
		}
		for name, t := range map[string]*time.Time{"from": &q.From, "to": &q.To} {
			value := params.Get(name)
			if value == "" {
				continue
			}
			var err error
			if *t, err = time.Parse(time.RFC3339, value); err != nil {
				http.Error(w, name+" isn't a time", http.StatusBadRequest)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), historyTimeout)
		defer cancel()
		h, err := s.History(ctx, q)
		if err != nil {
			slog.Error("history", "id", q.ID, "err", err)
			http.Error(w, "couldn't read the audit trail", http.StatusBadGateway)
			return
		}
		if h == nil {
			http.Error(w, "nothing recorded with that ID", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(h)
	})
}
