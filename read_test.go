package imagebank

import (
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
)

func idsOf(entries []entry) []int64 {
	ids := make([]int64, 0, len(entries))
	for index := range entries {
		ids = append(ids, entries[index].ID)
	}
	return ids
}

func gallery() *fakeBank {
	named := sprite(3, "game/icons", "")
	named.Name = "Sword"
	named.Annotation = annotation{Status: verdictKeep, Rating: 4, Note: "clean edges", Tags: []string{"hud"}}
	return &fakeBank{
		entries: []entry{
			sprite(5, "game/heroes", "a red knight"), sprite(4, "game/heroes", "a red knight"),
			named, sprite(2, "game/heroes", "a red knight, side view"), sprite(1, "web/heroes", "a red knight"),
		},
		images: map[string][]byte{hashOfID(5): []byte("bytes")},
	}
}

func TestOverviewCountsEveryPageOfTheBank(t *testing.T) {
	fake := &fakeBank{}
	for id := int64(walkPageSize + 2); id > 0; id-- {
		fake.entries = append(fake.entries, sprite(id, "game/heroes", "a knight"))
	}
	fake.entries[1].Annotation.Status = verdictReject
	fake.entries = append(fake.entries, sprite(1000, "web/icons", ""))
	view := answered[overview](t.Context(), t, served(t, fake), operationOverview, callOf(t, operationOverview, "", nil))
	if view.Total != walkPageSize+3 || view.Counts.Reject != 1 || view.Counts.Unreviewed != walkPageSize+2 {
		t.Errorf("total %d and counts %+v, want every entry of both pages", view.Total, view.Counts)
	}
	if len(view.Projects) != 2 || view.Projects[0].Count != walkPageSize+2 {
		t.Fatalf("projects = %+v", view.Projects)
	}
	if cover := view.Projects[0].Collections[0].Cover; cover != hashOfID(walkPageSize+2) {
		t.Errorf("cover = %q, want the newest image", cover)
	}
	want := []generatorSummary{{Name: "pixellab", Count: walkPageSize + 2}, {Name: "", Count: 1}}
	if !slices.Equal(view.Generators, want) {
		t.Errorf("generators = %+v, want %+v", view.Generators, want)
	}
}

func TestSearchGivesTheImagesThatMatch(t *testing.T) {
	next := func(offset int) *int { return &offset }
	cases := map[string]struct {
		values map[string]string
		ids    []int64
		total  int
		next   *int
	}{
		"everything, newest first":         {nil, []int64{5, 4, 3, 2, 1}, 5, nil},
		"a page and where the next starts": {map[string]string{paramLimit: "2", paramOffset: "1"}, []int64{4, 3}, 5, next(3)},
		"a lot":                            {map[string]string{paramProject: "game", paramCollection: "icons"}, []int64{3}, 1, nil},
		"a verdict":                        {map[string]string{paramStatus: "keep"}, []int64{3}, 1, nil},
		"a lowest rating":                  {map[string]string{paramRating: "4"}, []int64{3}, 1, nil},
		"no rating asked":                  {map[string]string{paramRating: "0"}, []int64{5, 4, 3, 2, 1}, 5, nil},
		"a name in another case":           {map[string]string{paramFind: "sword"}, []int64{3}, 1, nil},
		"a word of a tag":                  {map[string]string{paramFind: "HUD"}, []int64{3}, 1, nil},
		"a tag":                            {map[string]string{paramTag: "hud"}, []int64{3}, 1, nil},
		"a tag no image carries":           {map[string]string{paramTag: "hu"}, []int64{}, 0, nil},
		"a note":                           {map[string]string{paramFind: "edges"}, []int64{3}, 1, nil},
		"a prompt":                         {map[string]string{paramFind: "side view"}, []int64{2}, 1, nil},
		"the start of a hash":              {map[string]string{paramFind: "4aaa"}, []int64{4}, 1, nil},
		"no generator":                     {map[string]string{paramSource: sourceHandMade}, []int64{3}, 1, nil},
		"oldest first, paged":              {map[string]string{paramOrder: orderOldest, paramLimit: "2"}, []int64{1, 2}, 5, next(2)},
		"past the end":                     {map[string]string{paramOrder: orderOldest, paramOffset: "9"}, []int64{}, 5, nil},
	}
	instance := served(t, gallery())
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			answer := answered[searchAnswer](t.Context(), t, instance, operationSearch, callOf(t, operationSearch, "", want.values))
			if !slices.Equal(idsOf(answer.Entries), want.ids) || answer.Total != want.total {
				t.Errorf("ids %v of %d, want %v of %d", idsOf(answer.Entries), answer.Total, want.ids, want.total)
			}
			if (answer.Next == nil) != (want.next == nil) || answer.Next != nil && *answer.Next != *want.next {
				t.Errorf("next = %v, want %v", answer.Next, want.next)
			}
		})
	}
}

func TestSearchRefusesAValueItCannotRead(t *testing.T) {
	instance := served(t, gallery())
	for param, values := range map[string]map[string]string{
		paramStatus:     {paramStatus: "approved"},
		paramRating:     {paramRating: "6"},
		paramLimit:      {paramLimit: "501"},
		paramOffset:     {paramOffset: "-1"},
		paramOrder:      {paramOrder: "random"},
		paramSource:     {paramSource: "drawn"},
		paramCollection: {paramCollection: "icons"},
	} {
		_, err := instance.Run(t.Context(), operationSearch, callOf(t, operationSearch, "", values))
		if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != param {
			t.Errorf("%v: error = %v, want --%s refused", values, err, param)
		}
	}
}

func TestShowGivesTheHistoryAndTheImagesOfTheSamePromptInTheProject(t *testing.T) {
	detail := answered[entryDetail](t.Context(), t, served(t, gallery()), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "5"}))
	if detail.Entry.ID != 5 || len(detail.Journal) != 1 || detail.Journal[0].After != "keep" {
		t.Errorf("detail = %+v", detail)
	}
	if near := idsOf(detail.Near); !slices.Equal(near, []int64{4}) {
		t.Errorf("near = %v, want 4 alone: 2 has another prompt, 1 another project", near)
	}
}

func TestShowFindsTheSamePromptPastTheFirstPage(t *testing.T) {
	fake := &fakeBank{entries: []entry{sprite(1, "game/heroes", "a knight")}}
	for id := int64(2); id <= walkPageSize+1; id++ {
		fake.entries = append(fake.entries, sprite(id, "game/heroes", "a knight, side view"))
	}
	fake.entries = append(fake.entries, sprite(walkPageSize+2, "game/heroes", "a knight"))
	values := map[string]string{paramEntry: strconv.Itoa(walkPageSize + 2)}
	detail := answered[entryDetail](t.Context(), t, served(t, fake), operationShow, callOf(t, operationShow, "", values))
	if near := idsOf(detail.Near); !slices.Equal(near, []int64{1}) {
		t.Errorf("near = %v, want 1, on the second page of the selection", near)
	}
}

func TestShowGivesAFewImagesOfAPromptThatHasMany(t *testing.T) {
	fake := &fakeBank{}
	for id := range int64(maxNear + 5) {
		fake.entries = append(fake.entries, sprite(id+1, "game/heroes", "a knight"))
	}
	detail := answered[entryDetail](t.Context(), t, served(t, fake), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "1"}))
	if len(detail.Near) != maxNear {
		t.Errorf("%d images near, want %d", len(detail.Near), maxNear)
	}
}

func TestContentAndFetchGiveTheBytesOfAnImage(t *testing.T) {
	instance := served(t, gallery())
	values := map[string]string{paramHash: hashOfID(5)}
	content := answered[imageContent](t.Context(), t, instance, operationContent, callOf(t, operationContent, "", values))
	if want := (imageContent{Format: "png", Data: base64.StdEncoding.EncodeToString([]byte("bytes"))}); content != want {
		t.Errorf("content = %+v, want %+v", content, want)
	}
	output, err := instance.Run(t.Context(), operationFetch, callOf(t, operationFetch, "", values))
	if err != nil {
		t.Fatal(err)
	}
	written, err := io.ReadAll(output.Stream)
	if err = errors.Join(err, output.Stream.Close()); err != nil {
		t.Fatal(err)
	}
	if string(written) != "bytes" {
		t.Errorf("fetch wrote %q", written)
	}
}

func TestAHashThatIsNotOneNeverReachesTheBank(t *testing.T) {
	instance := served(t, gallery())
	for _, hash := range []string{"", "5a", "../../entries/5", hashOfID(5)[1:] + "Z"} {
		_, err := instance.Run(t.Context(), operationContent, callOf(t, operationContent, "", map[string]string{paramHash: hash}))
		if _, isValue := errors.AsType[*ValueError](err); !isValue {
			t.Errorf("%q: error = %v, want the hash refused", hash, err)
		}
	}
}

func TestEachRefusalOfTheBankHasItsOwnError(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	for status, want := range map[int]error{
		http.StatusNotFound:              contracts.ErrConnectorNotFound,
		http.StatusConflict:              ErrNameTaken,
		http.StatusRequestEntityTooLarge: contracts.ErrConnectorTooLarge,
		http.StatusUnsupportedMediaType:  ErrImageFormat,
		http.StatusServiceUnavailable:    ErrBankBusy,
	} {
		fake.status = status
		if _, err := instance.Run(t.Context(), operationOverview, callOf(t, operationOverview, "", nil)); !errors.Is(err, want) {
			t.Errorf("status %d: error = %v, want %v", status, err, want)
		}
	}
	fake.status, fake.reason = http.StatusBadRequest, "the tag is empty"
	_, err := instance.Run(t.Context(), operationOverview, callOf(t, operationOverview, "", nil))
	if refused, isRefused := errors.AsType[*RefusalError](err); !isRefused || refused.Reason != fake.reason || refused.Status != fake.status {
		t.Errorf("error = %v, want the reason of the bank", err)
	}
}

func everyCall(t *testing.T) map[string]contracts.OperationCall {
	t.Helper()
	entryValue := map[string]string{paramEntry: "5"}
	annotated := maps.Clone(entryValue)
	annotated[paramStatus] = "keep"
	return map[string]contracts.OperationCall{
		operationOverview: callOf(t, operationOverview, "", nil),
		operationSearch:   callOf(t, operationSearch, "", nil),
		operationShow:     callOf(t, operationShow, "", entryValue),
		operationContent:  callOf(t, operationContent, "", map[string]string{paramHash: hashOfID(5)}),
		operationFetch:    callOf(t, operationFetch, "", map[string]string{paramHash: hashOfID(5)}),
		operationAnnotate: callOf(t, operationAnnotate, "game/heroes", annotated),
		operationStore:    callOf(t, operationStore, "game/heroes", nil),
		operationTriage:   callOf(t, operationTriage, "game/heroes", map[string]string{paramChanges: `[{"id":5,"status":"keep"}]`}),
	}
}

func TestEveryOperationStopsWhenItsCallIsCancelled(t *testing.T) {
	instance := served(t, gallery())
	for operation, call := range everyCall(t) {
		connectortest.CheckConnectorHonoursCancel(t, instance, connectortest.Invocation{Operation: operation, Call: call})
	}
}

func TestAStoppedBankIsReportedAsNeverReached(t *testing.T) {
	instance := connected(t, filepath.Join(t.TempDir(), "absent.sock"))
	for operation, call := range everyCall(t) {
		_, err := instance.Run(t.Context(), operation, call)
		if !errors.Is(err, ErrBankUnreachable) || !errors.Is(err, contracts.ErrConnectorUnsent) {
			t.Errorf("%s: error = %v, want the bank unreachable and nothing sent", operation, err)
		}
	}
}
