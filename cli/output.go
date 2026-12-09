package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/hilli/go-hue-cli/hue"
)

// emit writes JSON for agent commands and --json, otherwise a human table.
func (a *app) emit(value any, agent bool) error {
	if agent || a.json {
		if err := json.NewEncoder(a.out).Encode(value); err != nil {
			return errors.New("cannot write JSON output")
		}
		return nil
	}
	return humanOutput(a.out, value)
}

func humanOutput(out io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return errors.New("cannot render result")
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if len(data) > 0 && data[0] == '[' {
		var items []hue.Resource
		if json.Unmarshal(data, &items) != nil {
			return errors.New("cannot render resource list")
		}
		if len(items) == 0 {
			_, err = fmt.Fprintln(w, "No resources found.")
		} else {
			_, err = io.WriteString(w, listTable(items))
		}
	} else {
		var item hue.Resource
		if json.Unmarshal(data, &item) != nil {
			return errors.New("cannot render resource")
		}
		keys := make([]string, 0, len(item))
		for key := range item {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if _, err = fmt.Fprintf(w, "%s\t%s\n", hue.Printable(key), scalarValue(item[key])); err != nil {
				break
			}
		}
	}
	if err != nil {
		return errors.New("cannot write human-readable output")
	}
	if err := w.Flush(); err != nil {
		return errors.New("cannot write human-readable output")
	}
	return nil
}

// listTable renders ID, NAME and TYPE plus each optional column that has a
// value in at least one row.
func listTable(items []hue.Resource) string {
	columns := []struct {
		header   string
		value    func(hue.Resource) string
		optional bool
	}{
		{"ID", func(r hue.Resource) string { return hue.Printable(r.Text("id")) }, false},
		{"NAME", func(r hue.Resource) string { return hue.Printable(r.Name()) }, false},
		{"TYPE", func(r hue.Resource) string { return hue.Printable(r.Text("type")) }, false},
		{"ON", func(r hue.Resource) string { return nestedValue(r["on"], "on") }, true},
		{"BRIGHTNESS", func(r hue.Resource) string { return nestedValue(r["dimming"], "brightness") }, true},
		{"ENABLED", func(r hue.Resource) string { return scalarValue(r["enabled"]) }, true},
		{"OWNER", func(r hue.Resource) string { return nestedValue(r["owner"], "rid") }, true},
		{"ADDRESS", func(r hue.Resource) string { return hue.Printable(r.Text("address")) }, true},
	}
	rows := make([][]string, len(items)+1)
	for _, column := range columns {
		values := make([]string, len(items))
		used := !column.optional
		for i, item := range items {
			values[i] = column.value(item)
			used = used || (values[i] != "" && values[i] != "-")
		}
		if !used {
			continue
		}
		rows[0] = append(rows[0], column.header)
		for i, v := range values {
			rows[i+1] = append(rows[i+1], v)
		}
	}
	var b strings.Builder
	for _, row := range rows {
		b.WriteString(strings.Join(row, "\t") + "\n")
	}
	return b.String()
}

func nestedValue(raw json.RawMessage, key string) string {
	var obj hue.Resource
	_ = json.Unmarshal(raw, &obj)
	return scalarValue(obj[key])
}

func scalarValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "-"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return hue.Printable(s)
	}
	return hue.Printable(string(raw))
}
