package imagebank

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const (
	bankName = "sprites"
	pngOf    = "image/png"
	pngFile  = "\x89PNG\r\n\x1a\npixels"
)

type recordedWrite struct {
	path   string
	client string
	actor  string
	change annotationChange
	form   newEntry
	image  []byte
}

type fakeBank struct {
	entries  []entry
	images   map[string][]byte
	writes   []recordedWrite
	written  func()
	refuseAt int
	cutAt    int
	flood    int
	padding  int
	lightest int
	page     map[string]any
	kind     string
	leaving  bool
	socket   string
	lists    int
	status   int
	reason   string
	report   func(error)
}

func (f *fakeBank) check(err error) {
	if err != nil {
		f.report(err)
	}
}

func (f *fakeBank) numberOf(raw string) int {
	if raw == "" {
		return 0
	}
	number, err := strconv.Atoi(raw)
	f.check(err)
	return number
}

func (f *fakeBank) reply(answer http.ResponseWriter, value any) {
	f.check(json.NewEncoder(answer).Encode(value))
	if f.padding > 0 {
		_, err := answer.Write(bytes.Repeat([]byte(" "), f.padding))
		f.check(err)
	}
}

func fakeStart() time.Time {
	return time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
}

func (f *fakeBank) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(answer http.ResponseWriter, _ *http.Request) {
		f.reply(answer, map[string]string{"status": "ok", "version": "0.4.0"})
	})
	mux.HandleFunc("GET /v1/projects", func(answer http.ResponseWriter, _ *http.Request) {
		f.reply(answer, f.named("collections", func(item *entry) string { return item.Project }))
	})
	mux.HandleFunc("GET /v1/projects/{project}/collections", func(answer http.ResponseWriter, request *http.Request) {
		f.reply(answer, f.named("metadata", func(item *entry) string {
			if item.Project != request.PathValue("project") {
				return ""
			}
			return item.Collection
		}))
	})
	mux.HandleFunc("GET /v1/entries", f.list)
	mux.HandleFunc("POST /v1/entries", f.store)
	mux.HandleFunc("GET /v1/entries/{id}", f.withEntry(func(answer http.ResponseWriter, item *entry) { f.reply(answer, item) }))
	mux.HandleFunc("GET /v1/entries/{id}/history", f.withEntry(func(answer http.ResponseWriter, _ *entry) {
		f.reply(answer, []map[string]any{{"at": fakeStart(), "actor": "owner", "field": "status", "before": nil, "after": "keep", "via": "mcp"}})
	}))
	mux.HandleFunc("PATCH /v1/entries/{id}/annotation", f.patch)
	mux.HandleFunc("GET /v1/images/{hash}", func(answer http.ResponseWriter, request *http.Request) {
		content, held := f.images[request.PathValue("hash")]
		if !held {
			answer.WriteHeader(http.StatusNotFound)
			return
		}
		answer.Header().Set("Content-Type", cmp.Or(f.kind, pngOf))
		_, err := answer.Write(content)
		f.check(err)
	})
	return http.HandlerFunc(func(answer http.ResponseWriter, request *http.Request) {
		if f.status != 0 {
			answer.Header().Set("Location", request.URL.Path)
			answer.WriteHeader(f.status)
			f.reply(answer, map[string]any{"error": map[string]string{"code": "x", "message": f.reason}})
			return
		}
		mux.ServeHTTP(answer, request)
	})
}

func (f *fakeBank) named(detail string, nameOf func(*entry) string) []map[string]any {
	counts := make(map[string]int)
	names := []string{}
	for index := range f.entries {
		name := nameOf(&f.entries[index])
		if name != "" && counts[name] == 0 {
			names = append(names, name)
		}
		counts[name]++
	}
	slices.Sort(names)
	rows := make([]map[string]any, 0, len(names))
	for _, name := range names {
		rows = append(rows, map[string]any{"name": name, "entries": counts[name], detail: 1})
	}
	return rows
}

func (f *fakeBank) withEntry(use func(http.ResponseWriter, *entry)) http.HandlerFunc {
	return func(answer http.ResponseWriter, request *http.Request) {
		for index := range f.entries {
			if strconv.FormatInt(f.entries[index].ID, 10) == request.PathValue("id") {
				use(answer, &f.entries[index])
				return
			}
		}
		answer.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeBank) list(answer http.ResponseWriter, request *http.Request) {
	f.lists++
	query := request.URL.Query()
	if !takesQuery(query) {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	limit := f.numberOf(query.Get("limit"))
	switch {
	case f.page != nil:
		f.reply(answer, f.page)
		return
	case f.flood > 0:
		f.reply(answer, f.flooded(limit))
		return
	case f.lightest > 0 && limit > f.lightest:
		_, err := answer.Write(bytes.Repeat([]byte(" "), maxResponseBytes+1))
		f.check(err)
		return
	}
	if place := query.Get("project"); place != "" && !slices.ContainsFunc(f.entries, func(item entry) bool {
		return item.Project == place && admits(query.Get("collection"), item.Collection)
	}) {
		answer.WriteHeader(http.StatusNotFound)
		return
	}
	least := f.numberOf(query.Get("min_rating"))
	matches := []entry{}
	for index := range f.entries {
		item := f.entries[index]
		if admits(query.Get("project"), item.Project) && admits(query.Get("collection"), item.Collection) &&
			admits(query.Get("status"), string(item.Annotation.Status)) && admits(query.Get("generator"), item.generator()) &&
			item.Annotation.Rating >= least && carries(&item, query["tag"]) && writes(&item, query.Get("text")) {
			matches = append(matches, item)
		}
	}
	slices.SortFunc(matches, func(left, right entry) int {
		return cmp.Or(right.CreatedAt.Compare(left.CreatedAt), cmp.Compare(right.ID, left.ID))
	})
	total := any(len(matches))
	if cursor := query.Get("after"); cursor != "" {
		place := slices.IndexFunc(f.entries, func(item entry) bool { return cursorOf(&item) == cursor })
		if place < 0 {
			answer.WriteHeader(http.StatusBadRequest)
			return
		}
		last := &f.entries[place]
		matches = slices.DeleteFunc(matches, func(item entry) bool {
			return cmp.Or(item.CreatedAt.Compare(last.CreatedAt), cmp.Compare(item.ID, last.ID)) >= 0
		})
		total = nil
	}
	given := matches[:min(limit, len(matches))]
	var next any
	if len(given) == limit {
		next = cursorOf(&given[limit-1])
	}
	f.reply(answer, map[string]any{"entries": given, "total": total, "next": next})
}

func (f *fakeBank) flooded(limit int) map[string]any {
	left := f.flood - (f.lists-1)*limit
	given := slices.Repeat([]entry{sprite(1, "game/heroes", "")}, min(limit, left))
	var next any
	if len(given) == limit {
		next = cursorOf(&given[0])
	}
	return map[string]any{"entries": given, "total": f.flood, "next": next}
}

func takesQuery(query url.Values) bool {
	known := []string{"project", "collection", "status", "generator", "min_rating", "tag", "text", "limit", "after"}
	for name, values := range query {
		if !slices.Contains(known, name) {
			return false
		}
		if slices.Contains([]string{"project", "collection", "generator", "tag"}, name) && !areSlugs(values) {
			return false
		}
	}
	text := query.Get("text")
	return utf8.ValidString(text) && len(text) <= 1024
}

func areSlugs(names []string) bool {
	shape := regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	return !slices.ContainsFunc(names, func(name string) bool { return !shape.MatchString(name) })
}

func cursorOf(item *entry) string {
	return fmt.Sprintf("%d.%d", item.CreatedAt.UnixMilli(), item.ID)
}

func carries(item *entry, tags []string) bool {
	return !slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(item.Annotation.Tags, tag) })
}

func writes(item *entry, text string) bool {
	texts := []string{item.Name, item.Annotation.Note, item.prompt()}
	if item.Generation != nil {
		texts = append(texts, item.Generation.Negative)
	}
	return slices.ContainsFunc(texts, func(held string) bool {
		return strings.Contains(strings.ToLower(held), strings.ToLower(text))
	})
}

func admits(wanted, held string) bool {
	return wanted == "" || wanted == held
}

func recordOf(request *http.Request) recordedWrite {
	return recordedWrite{path: request.URL.Path, client: request.Header.Get(headerClient), actor: request.Header.Get(headerActor)}
}

func (f *fakeBank) patch(answer http.ResponseWriter, request *http.Request) {
	if f.refuseAt > 0 && len(f.writes)+1 == f.refuseAt {
		answer.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	place := slices.IndexFunc(f.entries, func(item entry) bool { return entryPath(item.ID)+"/annotation" == request.URL.Path })
	if place < 0 {
		answer.WriteHeader(http.StatusNotFound)
		return
	}
	write := recordOf(request)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&write.change); err != nil || !write.change.isTaken() {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	held := &f.entries[place].Annotation
	held.take(&write.change)
	f.writes = append(f.writes, write)
	if f.written != nil {
		f.written()
	}
	if len(f.writes) == f.cutAt {
		connection, _, err := http.NewResponseController(answer).Hijack()
		f.check(err)
		f.check(connection.Close())
		return
	}
	if f.leaving {
		answer.Header().Set("Connection", "close")
		f.check(os.Remove(f.socket))
	}
	f.reply(answer, held)
}

func (c *annotationChange) isTaken() bool {
	moved := slices.Concat(c.TagsAdd, c.TagsRemove)
	return areSlugs(moved) && len(moved) <= 256 && (c.Note == nil || len(*c.Note) <= 65_536) &&
		len(c.NoteIfEmpty) <= 65_536 && (c.Note == nil || c.NoteIfEmpty == "")
}

func (a *annotation) take(change *annotationChange) {
	a.Status = cmp.Or(change.Status, a.Status)
	if change.Rating != nil {
		a.Rating = *change.Rating
	}
	if change.Note != nil {
		a.Note = *change.Note
	}
	a.Note = cmp.Or(a.Note, change.NoteIfEmpty)
	kept := slices.DeleteFunc(slices.Concat(a.Tags, change.TagsAdd), func(tag string) bool { return slices.Contains(change.TagsRemove, tag) })
	slices.Sort(kept)
	a.Tags = slices.Compact(kept)
}

func (e *newEntry) isTaken() bool {
	made := e.Generation
	return areSlugs([]string{e.Project, e.Collection}) &&
		(made == nil || areSlugs([]string{made.Generator}) && len(made.Prompt) <= 65_536 && len(made.Negative) <= 65_536)
}

func (f *fakeBank) store(answer http.ResponseWriter, request *http.Request) {
	write := recordOf(request)
	file, _, err := request.FormFile("image")
	if err != nil {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	write.image, err = io.ReadAll(file)
	f.check(errors.Join(err, file.Close()))
	if err := json.Unmarshal([]byte(request.FormValue("entry")), &write.form); err != nil || !write.form.isTaken() {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	if http.DetectContentType(write.image) != pngOf {
		answer.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if slices.ContainsFunc(f.entries, func(item entry) bool {
		return item.Project == write.form.Project && item.Collection == write.form.Collection && strings.EqualFold(item.Name, write.form.Name)
	}) {
		answer.WriteHeader(http.StatusConflict)
		return
	}
	f.writes = append(f.writes, write)
	answer.WriteHeader(http.StatusCreated)
	f.reply(answer, entry{ID: 99, Project: write.form.Project, Collection: write.form.Collection, Name: write.form.Name, Generation: scrubbed(write.form.Generation)})
}

func scrubbed(made *generation) *generation {
	if made == nil {
		return nil
	}
	kept := *made
	kept.Options = maps.Clone(made.Options)
	maps.DeleteFunc(kept.Options, func(key string, _ json.RawMessage) bool {
		return key != "client" && key != "name"
	})
	return &kept
}

func hashOfID(id int64) string {
	digits := strconv.FormatInt(id, 10)
	return digits + strings.Repeat("a", hashLength-len(digits))
}

func sprite(id int64, lotName, prompt string) entry {
	project, collection, _ := strings.Cut(lotName, "/")
	item := entry{
		ID: id, Project: project, Collection: collection, Name: "sprite-" + strconv.FormatInt(id, 10), CreatedAt: fakeStart().Add(time.Duration(id/2) * time.Second),
		Image:      image{Hash: hashOfID(id), Format: "png", Width: 64, Height: 64, Bytes: 10},
		Annotation: annotation{Status: ui.GalleryUnreviewed, Tags: []string{}},
	}
	if prompt != "" {
		item.Generation = &generation{Generator: "pixellab", Prompt: prompt}
	}
	return item
}

func shortFolder() (string, error) {
	return os.MkdirTemp("", "bank")
}

func served(t *testing.T, fake *fakeBank) *connector.Instance {
	t.Helper()
	fake.report = func(err error) { t.Error(err) }
	folder, err := shortFolder()
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(folder, bankSocketName)
	fake.socket = socket
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: fake.handler(), ReadHeaderTimeout: time.Minute}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	t.Cleanup(func() {
		closed := server.Close()
		if served := <-stopped; !errors.Is(served, http.ErrServerClosed) {
			t.Error(served)
		}
		if err := errors.Join(closed, os.RemoveAll(folder)); err != nil {
			t.Error(err)
		}
	})
	return connected(t, socket)
}

func connected(t *testing.T, socket string) *connector.Instance {
	t.Helper()
	instance, err := Connector().Build(context.Background(), connector.Config{
		Instance: parsedName(t), Kind: kindImagebank, Settings: contracts.PluginConfig{Settings: map[string]string{settingSocket: socket}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := instance.Close(); err != nil {
			t.Error(err)
		}
	})
	return instance
}

func parsedName(t *testing.T) contracts.ConnectorName {
	t.Helper()
	name, err := contracts.ParseConnectorName(bankName)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func callOf(t *testing.T, operation, lotName string, values map[string]string) connector.OperationCall {
	t.Helper()
	call := connector.OperationCall{Target: parsedName(t), Values: values}
	if lotName != "" {
		scoped, err := connector.ParseScopedPath(lotName)
		if err != nil {
			t.Fatal(err)
		}
		call.Paths = map[string]connector.ScopedPath{paramLot: scoped}
	}
	if operation == operationFetch || operation == operationStore {
		call.MaxBytes = maxImageBytes
	}
	if operation == operationStore {
		call.Sources = map[string]io.Reader{paramFile: bytes.NewReader([]byte(pngFile))}
	}
	return call
}

func answered[Answer any](ctx context.Context, t *testing.T, instance *connector.Instance, operation string, call connector.OperationCall) Answer {
	t.Helper()
	output, err := instance.Run(ctx, operation, call)
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
	raw, isJSON := output.Data.(json.RawMessage)
	if !isJSON {
		t.Fatalf("%s answered %T, want JSON", operation, output.Data)
	}
	var answer Answer
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}
