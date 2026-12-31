package public

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/antispam"
	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/store"
)

// TestSubmissionCommittedBeforeResponse uses a real database: once the 202
// is observed, a separate connection already sees the row, and the HMAC key
// never reaches the database file.
func TestSubmissionCommittedBeforeResponse(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "js-server.db")
	st, err := store.OpenOrCreate(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	key, err := antispam.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hs := &harness{now: now, logs: &bytes.Buffer{}}
	hs.h = NewHandler(Config{Store: st, Log: slog.New(slog.NewTextHandler(hs.logs, nil)), Key: key,
		Now: func() time.Time { return hs.now }})
	hs.h.SetSites(BuildSites([]store.Site{{Name: "florists", Origins: []string{florists}, Modules: []string{"popover"}}},
		[]modules.Module{{Name: "popover", Source: []byte("//")}}))

	tok := hs.token(t, "florists", florists)
	data := `{"message":"Roses\u2028please","nested":{"k\u202e":[1,"x"]}}`
	rec := hs.do(req{method: http.MethodPost, target: "/in/florists/popover", header: submitHeader(florists),
		body: envelopeBody(tok, "", "{ \"message\": \"Roses\\u2028please\",\n \"nested\": {\"k\\u202e\": [1, \"x\"]} }")})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit = %d %s", rec.Code, rec.Body)
	}

	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var site, module, origin, receivedAt, stored string
	if err := db.QueryRow("SELECT site, module, origin, received_at, data FROM submissions").
		Scan(&site, &module, &origin, &receivedAt, &stored); err != nil {
		t.Fatalf("row not visible after 202: %v", err)
	}
	if site != "florists" || module != "popover" || origin != florists || stored != data ||
		receivedAt != hs.now.UTC().Format(store.TimeFormat) {
		t.Errorf("row = %s %s %s %s %s", site, module, origin, receivedAt, stored)
	}
	db.Close()
	st.Close()

	var raw []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + suffix)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		raw = append(raw, b...)
	}
	for _, form := range [][]byte{key, []byte(hex.EncodeToString(key)), []byte(base64.RawURLEncoding.EncodeToString(key)),
		[]byte(base64.StdEncoding.EncodeToString(key)), []byte(tok)} {
		if bytes.Contains(raw, form) {
			t.Errorf("database file holds the key or token (%q)", form)
		}
	}
	if strings.Contains(hs.logs.String(), tok) {
		t.Error("token logged")
	}
}
