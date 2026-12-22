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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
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
	refuseAt int
	endless  bool
	padding  int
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
		f.reply(answer, []map[string]any{{"at": fakeStart(), "actor": "owner", "field": "status", "before": nil, "after": "keep"}})
	}))
	mux.HandleFunc("PATCH /v1/entries/{id}/annotation", f.patch)
	mux.HandleFunc("GET /v1/images/{hash}", func(answer http.ResponseWriter, request *http.Request) {
		content, held := f.images[request.PathValue("hash")]
		if !held {
			answer.WriteHeader(http.StatusNotFound)
			return
		}
		answer.Header().Set("Content-Type", pngOf)
		_, err := answer.Write(content)
		f.check(err)
	})
	return http.HandlerFunc(func(answer http.ResponseWriter, request *http.Request) {
		if f.status != 0 {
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
	limit := f.numberOf(query.Get("limit"))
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
	switch {
	case f.endless:
		next = cursorOf(&f.entries[0])
	case len(given) == limit:
		next = cursorOf(&given[limit-1])
	}
	f.reply(answer, map[string]any{"entries": given, "total": total, "next": next})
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
	if !slices.ContainsFunc(f.entries, func(item entry) bool { return entryPath(item.ID)+"/annotation" == request.URL.Path }) {
		answer.WriteHeader(http.StatusNotFound)
		return
	}
	write := recordOf(request)
	if err := json.NewDecoder(request.Body).Decode(&write.change); err != nil {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	f.writes = append(f.writes, write)
	f.reply(answer, annotation{Status: write.change.Status})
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
	if err := json.Unmarshal([]byte(request.FormValue("entry")), &write.form); err != nil {
		answer.WriteHeader(http.StatusBadRequest)
		return
	}
	if http.DetectContentType(write.image) != pngOf {
		answer.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if slices.ContainsFunc(f.entries, func(item entry) bool {
		return item.Project == write.form.Project && item.Collection == write.form.Collection && item.Name == write.form.Name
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
		Annotation: annotation{Status: verdictUnreviewed, Tags: []string{}},
	}
	if prompt != "" {
		item.Generation = &generation{Generator: "pixellab", Prompt: prompt}
	}
	return item
}

func shortFolder() (string, error) {
	return os.MkdirTemp("", "bank")
}

func served(t *testing.T, fake *fakeBank) *contracts.ConnectorInstance {
	t.Helper()
	fake.report = func(err error) { t.Error(err) }
	folder, err := shortFolder()
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(folder, bankSocketName)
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

func connected(t *testing.T, socket string) *contracts.ConnectorInstance {
	t.Helper()
	instance, err := Connector().Build(context.Background(), contracts.ConnectorConfig{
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

func callOf(t *testing.T, operation, lotName string, values map[string]string) contracts.OperationCall {
	t.Helper()
	call := contracts.OperationCall{Target: parsedName(t), Values: values}
	if lotName != "" {
		scoped, err := contracts.ParseScopedPath(lotName)
		if err != nil {
			t.Fatal(err)
		}
		call.Paths = map[string]contracts.ScopedPath{paramLot: scoped}
	}
	if operation == operationFetch || operation == operationStore {
		call.MaxBytes = maxImageBytes
	}
	if operation == operationStore {
		call.Sources = map[string]io.Reader{paramFile: bytes.NewReader([]byte(pngFile))}
	}
	return call
}

func answered[Answer any](ctx context.Context, t *testing.T, instance *contracts.ConnectorInstance, operation string, call contracts.OperationCall) Answer {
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
