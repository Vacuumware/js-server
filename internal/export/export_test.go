package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Vacuumware/js-server/internal/safetext"
	"github.com/Vacuumware/js-server/internal/store"
)

// fakeSource serves subs in order, honouring afterID, and then returns err.
type fakeSource struct {
	subs []store.Submission
	err  error
}

func (f fakeSource) EachSubmission(_ context.Context, afterID int64, fn func(store.Submission) error) error {
	for _, s := range f.subs {
		if s.ID <= afterID {
			continue
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return f.err
}

func sub(id int64, data string) store.Submission {
	return store.Submission{ID: id, Site: "bakeries", Module: "popover", Origin: "https://bakeries.example",
		ReceivedAt: "2026-12-30T08:51:03.123Z", Data: data}
}

func TestWriteFormat(t *testing.T) {
	src := fakeSource{subs: []store.Submission{
		sub(1, `{"message":"hi","path":"/"}`),
		sub(2, `{}`),
		sub(5, `{"z":1,"a":[true,false,null,-1.5e+3,"x",{"k":[]}],"n":{"m":{"o":"\u00e9"}},"z":2}`),
	}}
	var b bytes.Buffer
	if err := Write(context.Background(), src, &b, 0); err != nil {
		t.Fatal(err)
	}
	want := `{"id":1,"site":"bakeries","module":"popover","origin":"https://bakeries.example","received_at":"2026-12-30T08:51:03.123Z","data":{"message":"hi","path":"/"}}
{"id":2,"site":"bakeries","module":"popover","origin":"https://bakeries.example","received_at":"2026-12-30T08:51:03.123Z","data":{}}
{"id":5,"site":"bakeries","module":"popover","origin":"https://bakeries.example","received_at":"2026-12-30T08:51:03.123Z","data":{"z":1,"a":[true,false,null,-1.5e+3,"x",{"k":[]}],"n":{"m":{"o":"é"}},"z":2}}
`
	if b.String() != want {
		t.Errorf("export =\n%s\nwant\n%s", b.String(), want)
	}

	b.Reset()
	if err := Write(context.Background(), src, &b, 2); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), `{"id":5,`) || strings.Count(b.String(), "\n") != 1 {
		t.Errorf("after 2 = %q", b.String())
	}
	b.Reset()
	if err := Write(context.Background(), src, &b, 5); err != nil || b.Len() != 0 {
		t.Errorf("after 5 = %q %v", b.String(), err)
	}
}

func TestWriteSafeText(t *testing.T) {
	const evil = "\x1b[2J\u009b\x7f\u2028\u2029\u202e\ufeff\U000E0001\"\\"
	data := map[string]any{
		"msg" + evil: "v" + evil,
		"nested": map[string]any{
			"k" + evil: []any{"a" + evil, map[string]any{"deep" + evil: "d" + evil}},
		},
		"list": []any{evil, 1.5, true, nil},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	src := fakeSource{subs: []store.Submission{{
		ID: 7, Site: "florists" + evil, Module: "popover" + evil, Origin: "https://florists.example" + evil,
		ReceivedAt: "2026-12-30T08:51:03.123Z" + evil, Data: string(raw),
	}}}
	var b bytes.Buffer
	if err := Write(context.Background(), src, &b, 0); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, r := range strings.TrimSuffix(out, "\n") {
		if safetext.NeedsEscape(r) {
			t.Errorf("raw U+%04X in export", r)
		}
	}
	for _, esc := range []string{`\u001b`, `\u009b`, `\u007f`, `\u2028`, `\u2029`, `\u202e`, `\ufeff`, `\udb40\udc01`} {
		if !strings.Contains(out, esc) {
			t.Errorf("export lacks %s", esc)
		}
	}
	var line struct {
		ID         int64          `json:"id"`
		Site       string         `json:"site"`
		Module     string         `json:"module"`
		Origin     string         `json:"origin"`
		ReceivedAt string         `json:"received_at"`
		Data       map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &line); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	s := src.subs[0]
	if line.ID != 7 || line.Site != s.Site || line.Module != s.Module || line.Origin != s.Origin || line.ReceivedAt != s.ReceivedAt {
		t.Errorf("fields do not decode back: %+v", line)
	}
	if !reflect.DeepEqual(line.Data, data) {
		t.Errorf("data = %#v\nwant %#v", line.Data, data)
	}
}

func TestWriteRejectsBadData(t *testing.T) {
	for _, data := range []string{``, `[]`, `"x"`, `1`, `null`, `{"a":1}{}`, `{"a":1} 2`, `{"a":`, `{"a":1}x`, `{a:1}`} {
		var b bytes.Buffer
		err := Write(context.Background(), fakeSource{subs: []store.Submission{sub(1, `{}`), sub(2, data)}}, &b, 0)
		if !errors.Is(err, errBadData) {
			t.Errorf("data %q: err = %v", data, err)
		}
	}
}

func TestWriteReturnsSourceError(t *testing.T) {
	boom := errors.New("boom")
	var b bytes.Buffer
	if err := Write(context.Background(), fakeSource{subs: []store.Submission{sub(1, `{}`)}, err: boom}, &b, 0); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestAppendValue(t *testing.T) {
	for in, want := range map[string]string{
		`"a\u001b"`:                       `"a\u001b"`,
		"\"\u202e\"":                      `"\u202e"`,
		`12.50`:                           `12.50`,
		`true`:                            `true`,
		`null`:                            `null`,
		"[1,\"\u2028\",{\"k\u202e\":{}}]": `[1,"\u2028",{"k\u202e":{}}]`,
		`{"a":[]}`:                        `{"a":[]}`,
	} {
		got, err := AppendValue(nil, in)
		if err != nil || string(got) != want {
			t.Errorf("AppendValue(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{``, `1 2`, `[1`, `]`, `{"a":1}x`, `"x`} {
		if _, err := AppendValue(nil, bad); err == nil {
			t.Errorf("AppendValue(%q) succeeded", bad)
		}
	}
}
