// Package export writes submissions as JSONL (spec §8). `jss export` and the
// status listener's /export.jsonl both use Write, so they produce identical
// bytes.
package export

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Vacuumware/js-server/internal/safetext"
	"github.com/Vacuumware/js-server/internal/store"
)

// Source streams stored submissions with id > afterID in ascending id order.
type Source interface {
	EachSubmission(ctx context.Context, afterID int64, fn func(store.Submission) error) error
}

// Write streams every submission with id > afterID to w, one compact JSON
// object per line. Every string, including each key and value at every
// nesting level of data, is written with the safe-text rule.
func Write(ctx context.Context, src Source, w io.Writer, afterID int64) error {
	bw := bufio.NewWriter(w)
	var line []byte
	err := src.EachSubmission(ctx, afterID, func(sub store.Submission) error {
		var err error
		if line, err = AppendLine(line[:0], sub); err != nil {
			return err
		}
		_, err = bw.Write(line)
		return err
	})
	if err != nil {
		return err
	}
	return bw.Flush()
}

// AppendLine appends one submission as a JSONL line, including the newline.
func AppendLine(dst []byte, sub store.Submission) ([]byte, error) {
	dst = append(dst, `{"id":`...)
	dst = strconv.AppendInt(dst, sub.ID, 10)
	dst = append(dst, `,"site":`...)
	dst = safetext.AppendJSON(dst, sub.Site)
	dst = append(dst, `,"module":`...)
	dst = safetext.AppendJSON(dst, sub.Module)
	dst = append(dst, `,"origin":`...)
	dst = safetext.AppendJSON(dst, sub.Origin)
	dst = append(dst, `,"received_at":`...)
	dst = safetext.AppendJSON(dst, sub.ReceivedAt)
	dst = append(dst, `,"data":`...)
	dst, err := appendData(dst, sub.Data)
	if err != nil {
		return nil, fmt.Errorf("submission %d: %w", sub.ID, err)
	}
	return append(dst, "}\n"...), nil
}

var (
	errBadData  = errors.New("stored data is not a single JSON object")
	errBadValue = errors.New("not a single JSON value")
)

func appendData(dst []byte, data string) ([]byte, error) {
	return appendJSON(dst, data, true)
}

// AppendValue appends one JSON value re-encoded compactly with the
// safe-text rule, as the data field of an export line is written.
func AppendValue(dst []byte, value string) ([]byte, error) {
	return appendJSON(dst, value, false)
}

// appendJSON re-encodes one JSON value token by token, keeping keys, their
// order, and values (numbers as written), and writing every key and string
// value with the safe-text rule. With objectOnly, the value must be an
// object.
func appendJSON(dst []byte, data string, objectOnly bool) ([]byte, error) {
	bad := errBadValue
	if objectOnly {
		bad = errBadData
	}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	// open holds, for each open object or array, whether it is an object and
	// how many tokens it has had so far (keys and values both count).
	type container struct {
		object bool
		n      int
	}
	var open []container
	for first := true; ; first = false {
		tok, err := dec.Token()
		if err == io.EOF && !first && len(open) == 0 {
			return dst, nil
		}
		if err != nil {
			return nil, bad
		}
		if first && objectOnly && tok != json.Delim('{') || !first && len(open) == 0 {
			return nil, bad
		}
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			open = open[:len(open)-1]
			dst = append(dst, byte(d))
			continue
		}
		if len(open) > 0 {
			c := &open[len(open)-1]
			if c.n > 0 {
				if c.object && c.n%2 == 1 {
					dst = append(dst, ':')
				} else {
					dst = append(dst, ',')
				}
			}
			c.n++
		}
		switch v := tok.(type) {
		case json.Delim:
			open = append(open, container{object: v == '{'})
			dst = append(dst, byte(v))
		case string:
			dst = safetext.AppendJSON(dst, v)
		case json.Number:
			dst = append(dst, v...)
		case bool:
			dst = strconv.AppendBool(dst, v)
		case nil:
			dst = append(dst, "null"...)
		}
	}
}
