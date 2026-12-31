package store

import (
	"context"
	"database/sql"
	"time"
)

// SiteCount is the number of submissions stored for one site name.
type SiteCount struct {
	Today, Total int64
}

// Report is everything the status page and `jss status` show from the
// database, read in one transaction.
type Report struct {
	Sites  []Site
	Files  []ModuleFile
	Reload Reload
	// Counts is keyed by the submissions' site column.
	Counts map[string]SiteCount
	Total  int64
	// Newest holds the newest submissions, by descending id.
	Newest []Submission
}

// Report reads the status data in one read transaction. Submissions
// received at or after since count as today's; at most newest submissions
// are returned in Newest.
func (s *Store) Report(ctx context.Context, since time.Time, newest int) (Report, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Report{}, err
	}
	defer tx.Rollback()
	var r Report
	if r.Sites, err = sitesTx(ctx, tx); err != nil {
		return Report{}, err
	}
	if r.Files, err = moduleFiles(ctx, tx); err != nil {
		return Report{}, err
	}
	if r.Reload, err = reloadRow(ctx, tx); err != nil {
		return Report{}, err
	}
	if r.Counts, r.Total, err = counts(ctx, tx, since); err != nil {
		return Report{}, err
	}
	if r.Newest, err = newestSubmissions(ctx, tx, newest); err != nil {
		return Report{}, err
	}
	return r, nil
}

// counts compares received_at as text: stored timestamps all have the same
// fixed-width UTC format, so text order is time order.
func counts(ctx context.Context, tx *sql.Tx, since time.Time) (map[string]SiteCount, int64, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT site, COUNT(*), COALESCE(SUM(received_at >= ?), 0) FROM submissions GROUP BY site",
		since.UTC().Format(TimeFormat))
	if err != nil {
		return nil, 0, err
	}
	out := map[string]SiteCount{}
	var total int64
	for rows.Next() {
		var site string
		var c SiteCount
		if err := rows.Scan(&site, &c.Total, &c.Today); err != nil {
			rows.Close()
			return nil, 0, err
		}
		out[site] = c
		total += c.Total
	}
	return out, total, closeRows(rows)
}

func newestSubmissions(ctx context.Context, tx *sql.Tx, limit int) ([]Submission, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT id, site, module, origin, received_at, data FROM submissions ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	var subs []Submission
	for rows.Next() {
		var sub Submission
		if err := rows.Scan(&sub.ID, &sub.Site, &sub.Module, &sub.Origin, &sub.ReceivedAt, &sub.Data); err != nil {
			rows.Close()
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, closeRows(rows)
}
