package core

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// The files an import reads: a CSV with any columns, a to-do list app's project export (CSV with TYPE and
// CONTENT columns), and a board app's export (JSON with lists and cards). Each becomes an importPlan.

const maxImportTasks = 2000

type importTodo struct {
	text string
	done bool
}

type importTask struct {
	key      string // tells it from the file's other tasks, the same each time the file is read
	title    string
	body     string
	section  string
	due      string
	repeat   string
	labels   []string
	priority *int
	status   string // open, in_progress, done or cancelled
	closed   *time.Time
	todos    []importTodo
	parent   int // index of the task it's part of, or -1
}

type importPlan struct {
	name  string
	board bool
	tasks []*importTask
	notes []string // what isn't kept as it was
}

func (pl *importPlan) add(t *importTask) error {
	if len(pl.tasks) == maxImportTasks {
		return errf(ErrTooLarge, "one import can bring at most %d tasks; split the file", maxImportTasks)
	}
	// A picture in the text would be fetched from wherever it points.
	t.body = strings.TrimSpace(strings.ReplaceAll(clip(cleanText(t.body), mailBodyChars), "![", "! ["))
	t.section = clip(oneLine(cleanText(t.section)), propNameChars-1)
	if full := oneLine(cleanText(t.title)); len(full) > 300 {
		t.title, t.body = clipBytes(full, 300), strings.TrimSpace(full+"\n\n"+t.body)
	} else {
		t.title = full
	}
	for i, l := range t.labels {
		t.labels[i] = clip(oneLine(cleanText(l)), 60)
	}
	t.labels = cleanLabels(t.labels)
	pl.tasks = append(pl.tasks, t)
	return nil
}

func (pl *importPlan) note(n int, one, many string) {
	if n == 1 {
		pl.notes = append(pl.notes, one)
	} else if n > 1 {
		pl.notes = append(pl.notes, fmt.Sprintf(many, n))
	}
}

func parseImport(file string, data []byte, now time.Time) (*importPlan, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(data) { // as spreadsheets still export
		data, _ = charmap.Windows1252.NewDecoder().Bytes(data)
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, errf(ErrInvalid, "the file is empty")
	}
	pl := &importPlan{name: strings.TrimSuffix(cleanFileName(file), path.Ext(file))}
	var err error
	if data[0] == '{' {
		err = pl.readBoard(data, now)
	} else {
		err = pl.readCSV(data, now)
	}
	if err == nil && len(pl.tasks) == 0 {
		err = errf(ErrInvalid, "there are no tasks in this file")
	}
	pl.name = clipBytes(cmp.Or(oneLine(cleanText(pl.name)), "Imported"), 80)
	return pl, err
}

// ---- board export ----

func (pl *importPlan) readBoard(data []byte, now time.Time) error {
	var b struct {
		Name  string `json:"name"`
		Lists []struct {
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			Closed bool    `json:"closed"`
			Pos    float64 `json:"pos"`
		} `json:"lists"`
		Cards []struct {
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			Desc   string  `json:"desc"`
			List   string  `json:"idList"`
			Closed bool    `json:"closed"`
			Due    string  `json:"due"`
			Done   bool    `json:"dueComplete"`
			Pos    float64 `json:"pos"`
			Labels []struct {
				Name  string `json:"name"`
				Color string `json:"color"`
			} `json:"labels"`
			Attachments []struct{} `json:"attachments"`
		} `json:"cards"`
		Checklists []struct {
			Card  string  `json:"idCard"`
			Pos   float64 `json:"pos"`
			Items []struct {
				Name  string  `json:"name"`
				State string  `json:"state"`
				Pos   float64 `json:"pos"`
			} `json:"checkItems"`
		} `json:"checklists"`
		Actions []struct {
			Type string `json:"type"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(data, &b); err != nil || b.Lists == nil || b.Cards == nil {
		return errf(ErrInvalid, "this JSON isn't a board export: it has no lists and cards")
	}
	pl.name, pl.board = cmp.Or(b.Name, pl.name), true
	lists, pos := map[string]int{}, map[string]float64{}
	for i, l := range b.Lists {
		lists[l.ID], pos[l.ID] = i, l.Pos
	}
	todos := map[string][]importTodo{}
	for _, cl := range b.Checklists {
		for _, it := range cl.Items {
			todos[cl.Card] = append(todos[cl.Card], importTodo{it.Name, it.State == "complete"})
		}
	}
	idx := make([]int, len(b.Cards))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(i, j int) int {
		x, y := b.Cards[i], b.Cards[j]
		return cmp.Or(cmp.Compare(pos[x.List], pos[y.List]), cmp.Compare(x.List, y.List), cmp.Compare(x.Pos, y.Pos))
	})
	files := 0
	for _, i := range idx {
		c := b.Cards[i]
		t := &importTask{key: cmp.Or(c.ID, c.Name), title: c.Name, body: c.Desc, status: "open", todos: todos[c.ID], parent: -1}
		closed := c.Closed
		if n, ok := lists[c.List]; ok {
			t.section = b.Lists[n].Name
			closed = closed || b.Lists[n].Closed
		}
		if at, err := time.Parse(time.RFC3339, c.Due); err == nil {
			t.due = at.In(now.Location()).Format("2006-01-02")
		}
		if c.Done {
			t.status = "done"
		} else if closed {
			t.status = "cancelled"
		}
		for _, l := range c.Labels {
			t.labels = append(t.labels, cmp.Or(l.Name, l.Color))
		}
		if strings.TrimSpace(t.title) == "" {
			t.title = "Untitled card"
		}
		files += len(c.Attachments)
		if err := pl.add(t); err != nil {
			return err
		}
	}
	comments := 0
	for _, a := range b.Actions {
		if a.Type == "commentCard" {
			comments++
		}
	}
	pl.note(comments, "1 comment stays behind.", "%d comments stay behind.")
	pl.note(files, "1 attached file stays behind.", "%d attached files stay behind.")
	return nil
}

// ---- CSV ----

// csvColumns are the names people give to the columns an import understands.
var csvColumns = map[string][]string{
	"id":       {"id", "task id", "key", "issue key"},
	"title":    {"title", "name", "task", "task name", "summary", "content", "subject", "to do", "todo", "item"},
	"body":     {"description", "notes", "note", "body", "details", "text", "desc"},
	"section":  {"section", "section/column", "list", "list name", "column", "stage", "group", "bucket"},
	"status":   {"status", "state"},
	"done":     {"completed", "done", "complete", "is completed", "completed at", "completed date", "date completed", "finished"},
	"due":      {"due", "due date", "deadline", "due at", "due on", "date", "end date"},
	"labels":   {"labels", "label", "tags", "tag"},
	"priority": {"priority"},
}

func (pl *importPlan) readCSV(data []byte, now time.Time) error {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	for _, d := range []rune{';', '\t'} {
		if bytes.Count(first, []byte(string(d))) > bytes.Count(first, []byte(string(r.Comma))) {
			r.Comma = d
		}
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errf(ErrInvalid, "this isn't a CSV Handoff can read: %s", err)
		}
		rows = append(rows, row)
	}
	at := map[string]int{}
	for i, h := range rows[0] {
		if h = strings.ToLower(oneLine(strings.ReplaceAll(h, "_", " "))); h != "" {
			if _, twice := at[h]; !twice {
				at[h] = i
			}
		}
	}
	_, typed := at["type"]
	if _, content := at["content"]; typed && content {
		return pl.readOutline(rows[1:], at, now)
	}
	col := map[string]int{}
	used := map[int]bool{}
	for field, names := range csvColumns {
		for _, n := range names {
			if i, ok := at[n]; ok && !used[i] {
				col[field], used[i] = i, true
				break
			}
		}
	}
	if _, ok := col["title"]; !ok {
		return errf(ErrInvalid, "no column says what each task is called: name one of them Title")
	}
	var extra []string
	for i, h := range rows[0] {
		if !used[i] && oneLine(h) != "" {
			extra = append(extra, clip(oneLine(h), 40))
		}
	}
	if len(extra) > 0 {
		pl.notes = append(pl.notes, "These columns aren't used: "+clip(strings.Join(extra, ", "), 300)+".")
	}
	get := func(row []string, field string) string {
		if i, ok := col[field]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	var dates []string
	for _, row := range rows[1:] {
		dates = append(dates, get(row, "due"), get(row, "done"))
	}
	dayFirst, unsure := slashOrder(dates)
	if unsure {
		pl.notes = append(pl.notes, "Dates like 03/04/2026 are read as month/day.")
	}
	_, hasSection := col["section"]
	same, badDates, untitled := map[string]int{}, 0, 0
	for _, row := range rows[1:] {
		t := &importTask{title: get(row, "title"), body: get(row, "body"), section: get(row, "section"), parent: -1}
		if t.title == "" {
			if strings.TrimSpace(strings.Join(row, "")) != "" {
				untitled++
			}
			continue
		}
		status := get(row, "status")
		var known bool
		if t.status, known = csvStatus(status); !known && !hasSection {
			t.section = status // a board's columns, by another name
		}
		if d := get(row, "done"); d != "" && !slices.Contains([]string{"false", "no", "0", "n", "-", "open", "incomplete"}, strings.ToLower(d)) {
			t.status = "done"
			if when, ok := readDate(d, dayFirst); ok {
				t.closed = &when
			}
		}
		if d := get(row, "due"); d != "" {
			if when, ok := readDate(d, dayFirst); ok {
				t.due = when.Format("2006-01-02")
			} else {
				badDates++
				t.body += "\n\nDue: " + d
			}
		}
		t.labels = strings.FieldsFunc(get(row, "labels"), func(r rune) bool { return r == ',' || r == ';' || r == '|' })
		t.priority = csvPriority(get(row, "priority"))
		t.key = rowKey(same, get(row, "id"), t.section, t.title)
		if err := pl.add(t); err != nil {
			return err
		}
	}
	pl.note(untitled, "1 row has no title and is left out.", "%d rows have no title and are left out.")
	pl.note(badDates, "1 due date can't be read; it's kept in the task's text.", "%d due dates can't be read; they're kept in the tasks' text.")
	return nil
}

// rowKey is a row's own id, or else its section and title, counting rows that share both.
func rowKey(same map[string]int, id, section, title string) string {
	k := "id " + id
	if id == "" {
		sum := sha256.Sum256([]byte(oneLine(section) + "\x00" + oneLine(title)))
		k = hex.EncodeToString(sum[:12])
	}
	if len(k) > 200 {
		sum := sha256.Sum256([]byte(k))
		k = hex.EncodeToString(sum[:])
	}
	same[k]++
	return fmt.Sprintf("%s %d", k, same[k])
}

func csvStatus(s string) (status string, known bool) {
	switch strings.ToLower(strings.ReplaceAll(s, "_", " ")) {
	case "done", "completed", "complete", "closed", "finished", "resolved":
		return "done", true
	case "in progress", "doing", "started", "active":
		return "in_progress", true
	case "archived", "cancelled", "canceled", "won't do":
		return "cancelled", true
	case "", "open", "to do", "todo", "not started", "new", "pending", "needs action", "incomplete":
		return "open", true
	}
	return "open", false
}

func csvPriority(s string) *int {
	names := []string{"urgent", "high", "medium", "low", "someday"}
	s = strings.ToLower(strings.TrimSpace(s))
	i := slices.Index(names, s)
	switch {
	case s == "critical" || s == "highest":
		i = 0
	case s == "normal":
		i = 2
	case s == "lowest" || s == "none":
		i = 4
	case len(s) == 1 && s[0] >= '0' && s[0] <= '4':
		i = int(s[0] - '0')
	}
	if i < 0 {
		return nil
	}
	return &i
}

var slashDate = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4}|\d{2})\b`)

// slashOrder finds out from all of a file's dates whether 03/04 is the 3rd of April, and says when nothing tells.
func slashOrder(dates []string) (dayFirst, unsure bool) {
	seen := false
	for _, d := range dates {
		if m := slashDate.FindStringSubmatch(d); m != nil {
			seen = true
			if len(m[1]) == 2 && m[1] > "12" {
				return true, false
			}
			if len(m[2]) == 2 && m[2] > "12" {
				return false, false
			}
		}
	}
	return false, seen
}

var dateLayouts = []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02", "2006/01/02", "2.1.2006",
	"Jan 2, 2006", "January 2, 2006", "2 Jan 2006", "2 January 2006", "Jan 2 2006", "January 2 2006"}

func readDate(s string, dayFirst bool) (time.Time, bool) {
	s = oneLine(s)
	layouts := dateLayouts
	if m := slashDate.FindString(s); m != "" {
		s, layouts = m, []string{"1/2/2006", "1/2/06"}
		if dayFirst {
			layouts = []string{"2/1/2006", "2/1/06"}
		}
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ---- to-do list export ----

var atLabel = regexp.MustCompile(`(^|\s)@([^\s@]+)`)

// readOutline reads rows typed section, task or note, where a task's indent makes it part of the one above
// and its labels are @words in its name.
func (pl *importPlan) readOutline(rows [][]string, at map[string]int, now time.Time) error {
	get := func(row []string, name string) string {
		if i, ok := at[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	section, badDates := "", 0
	same := map[string]int{}
	var above [5]int // the last task at each indent
	var last *importTask
	for i := range above {
		above[i] = -1
	}
	for _, row := range rows {
		text := get(row, "content")
		switch strings.ToLower(get(row, "type")) {
		case "section":
			section, last = text, nil
			for i := range above {
				above[i] = -1
			}
		case "note":
			if last != nil && text != "" {
				last.body = strings.TrimSpace(last.body + "\n\n" + strings.ReplaceAll(cleanText(text), "![", "! ["))
			}
		case "task":
			t := &importTask{body: get(row, "description"), section: section, status: "open", parent: -1}
			for _, m := range atLabel.FindAllStringSubmatch(text, -1) {
				t.labels = append(t.labels, m[2])
			}
			if t.title = strings.TrimSpace(atLabel.ReplaceAllString(text, "$1")); t.title == "" {
				t.title = text
			}
			if t.title == "" {
				continue
			}
			due, repeat, left := readWhen(get(row, "date"), now)
			t.due, t.repeat = due, repeat
			if d := get(row, "deadline"); d != "" {
				if deadline, _, bad := readWhen(d, now); bad != "" || t.due != "" {
					t.body += "\n\nDeadline: " + d
				} else {
					t.due = deadline
				}
			}
			if left != "" {
				badDates++
				t.body += "\n\nDue: " + left
			}
			if p := map[string]int{"1": 0, "2": 1, "3": 2, "4": 2}; get(row, "priority") != "" {
				if n, ok := p[get(row, "priority")]; ok {
					t.priority = &n
				}
			}
			indent := 1
			if s := get(row, "indent"); len(s) == 1 && s[0] >= '1' && s[0] <= '4' {
				indent = int(s[0] - '0')
			}
			for i := indent - 1; i > 0 && t.parent < 0; i-- {
				t.parent = above[i]
			}
			// A plain step of a task is a todo of it. One with a date, labels or text of its own stays a task.
			if t.parent >= 0 && t.due == "" && t.repeat == "" && len(t.labels) == 0 && strings.TrimSpace(t.body) == "" {
				up := pl.tasks[t.parent]
				up.todos = append(up.todos, importTodo{text: t.title})
				last = up
				continue
			}
			parent := ""
			if t.parent >= 0 {
				parent = pl.tasks[t.parent].key
			}
			t.key = rowKey(same, "", section+"\x00"+parent, t.title)
			if err := pl.add(t); err != nil {
				return err
			}
			last, above[indent] = t, len(pl.tasks)-1
			for i := indent + 1; i < len(above); i++ {
				above[i] = -1
			}
		}
	}
	pl.note(badDates, "1 date can't be read; it's kept in the task's text.", "%d dates can't be read; they're kept in the tasks' text.")
	return nil
}

var (
	timeOfDay = regexp.MustCompile(`(?i)\s*(@|at)?\s*\b\d{1,2}(:\d{2}\s*(am|pm)?|\s*(am|pm))\s*$`)
	everyDays = regexp.MustCompile(`^every (mon|tue|wed|thu|fri|sat|sun)[a-z]*$`)
	repeats   = map[string]string{"every day": "daily", "daily": "daily", "every weekday": "weekdays", "every workday": "weekdays", "every week": "weekly", "weekly": "weekly",
		"every 2 weeks": "biweekly", "every other week": "biweekly", "every month": "monthly", "monthly": "monthly", "every year": "yearly", "yearly": "yearly"}
)

// readWhen reads a date as people type it into a to-do list. left is the text when it isn't one it knows.
func readWhen(s string, now time.Time) (due, repeat, left string) {
	if s == "" {
		return "", "", ""
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	bare := oneLine(timeOfDay.ReplaceAllString(s, ""))
	low := strings.ToLower(bare)
	if r := repeats[low]; r != "" {
		if r == "weekdays" {
			for today.Weekday() == time.Saturday || today.Weekday() == time.Sunday {
				today = today.AddDate(0, 0, 1)
			}
		}
		return today.Format("2006-01-02"), r, ""
	}
	if m := everyDays.FindStringSubmatch(low); m != nil {
		for !strings.EqualFold(today.Weekday().String()[:3], m[1]) {
			today = today.AddDate(0, 0, 1)
		}
		return today.Format("2006-01-02"), "weekly", ""
	}
	if t, ok := readDate(bare, false); ok && !slashDate.MatchString(bare) {
		return t.Format("2006-01-02"), "", ""
	}
	for _, l := range []string{"Jan 2", "January 2", "2 Jan", "2 January"} {
		if t, err := time.Parse(l+" 2006", bare+" "+today.Format("2006")); err == nil { // without a year it's the next one
			if t.Before(today) {
				t = t.AddDate(1, 0, 0)
			}
			return t.Format("2006-01-02"), "", ""
		}
	}
	return "", "", s
}
