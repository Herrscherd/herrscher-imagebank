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
	"strings"
	"testing"
	"time"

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
	named.Annotation = annotation{Status: contracts.GalleryKeep, Rating: 4, Note: "clean edges", Tags: []string{"hud"}}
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
	fake.entries[1].Annotation.Status = contracts.GalleryReject
	fake.entries[2].Annotation.Status = contracts.GalleryMaybe
	fake.entries = append(fake.entries, sprite(1000, "web/icons", ""))
	view := answered[contracts.GalleryOverview](t.Context(), t, served(t, fake), operationOverview, callOf(t, operationOverview, "", nil))
	if want := (contracts.GalleryCounts{Unreviewed: walkPageSize + 1, Maybe: 1, Reject: 1}); view.Total != walkPageSize+3 || view.Counts != want {
		t.Errorf("total %d and counts %+v, want every entry of both pages", view.Total, view.Counts)
	}
	if len(view.Projects) != 2 || view.Projects[0].Count != walkPageSize+2 {
		t.Fatalf("projects = %+v", view.Projects)
	}
	if cover := view.Projects[0].Collections[0].Cover; cover != hashOfID(walkPageSize+2) {
		t.Errorf("cover = %q, want the newest image", cover)
	}
	want := []contracts.GalleryGenerator{{Name: "pixellab", Count: walkPageSize + 2}, {Name: "", Count: 1}}
	if !slices.Equal(view.Generators, want) {
		t.Errorf("generators = %+v, want %+v", view.Generators, want)
	}
}

func TestSearchGivesTheImagesThatMatch(t *testing.T) {
	bank := gallery()
	cursor := func(id int) string { return cursorOf(&bank.entries[5-id]) }
	cases := map[string]struct {
		values map[string]string
		ids    []int64
		total  int
		next   string
	}{
		"everything, newest first":    {nil, []int64{5, 4, 3, 2, 1}, 5, ""},
		"a page and where it stops":   {map[string]string{paramLimit: "2"}, []int64{5, 4}, 5, cursor(4)},
		"a lot":                       {map[string]string{paramProject: "game", paramCollection: "icons"}, []int64{3}, 1, ""},
		"a verdict":                   {map[string]string{paramStatus: "keep"}, []int64{3}, 1, ""},
		"a lowest rating":             {map[string]string{paramRating: "4"}, []int64{3}, 1, ""},
		"no rating asked":             {map[string]string{paramRating: "0"}, []int64{5, 4, 3, 2, 1}, 5, ""},
		"a name in another case":      {map[string]string{paramFind: "sword"}, []int64{3}, 1, ""},
		"a word of a tag":             {map[string]string{paramFind: "HUD"}, []int64{3}, 1, ""},
		"a tag":                       {map[string]string{paramTag: "hud"}, []int64{3}, 1, ""},
		"a tag no image carries":      {map[string]string{paramTag: "hu"}, []int64{}, 0, ""},
		"a note":                      {map[string]string{paramFind: "edges"}, []int64{3}, 1, ""},
		"a prompt":                    {map[string]string{paramFind: "side view"}, []int64{2}, 1, ""},
		"the start of a hash":         {map[string]string{paramFind: "4aaa"}, []int64{4}, 1, ""},
		"no generator":                {map[string]string{paramSource: sourceHandMade}, []int64{3}, 1, ""},
		"oldest first, paged":         {map[string]string{paramOrder: orderOldest, paramLimit: "2"}, []int64{1, 2}, 5, cursor(2)},
		"the page after an image":     {map[string]string{paramLimit: "2", paramAfter: cursor(4)}, []int64{3, 2}, noTotal, cursor(2)},
		"the last page":               {map[string]string{paramAfter: cursor(2)}, []int64{1}, noTotal, ""},
		"the last page, oldest first": {map[string]string{paramOrder: orderOldest, paramAfter: cursor(4)}, []int64{5}, noTotal, ""},
	}
	instance := served(t, bank)
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			answer := answered[searchAnswer](t.Context(), t, instance, operationSearch, callOf(t, operationSearch, "", want.values))
			if !slices.Equal(idsOf(answer.Entries), want.ids) || totalOf(&answer) != want.total {
				t.Errorf("ids %v of %d, want %v of %d", idsOf(answer.Entries), totalOf(&answer), want.ids, want.total)
			}
			if next := nextOf(&answer); next != want.next {
				t.Errorf("next = %q, want %q", next, want.next)
			}
		})
	}
}

const noTotal = -1

func totalOf(answer *searchAnswer) int {
	if answer.Total == nil {
		return noTotal
	}
	return *answer.Total
}

func nextOf(answer *searchAnswer) string {
	if answer.Next == nil {
		return ""
	}
	return *answer.Next
}

func (f *fakeBank) judgeAndAdd(judged int64) {
	place := slices.IndexFunc(f.entries, func(item entry) bool { return item.ID == judged })
	f.entries[place].Annotation.Status = contracts.GalleryReject
	if len(f.entries) < 6 {
		added := sprite(int64(len(f.entries)+1), "game/icons", "")
		added.CreatedAt = fakeStart().Add(time.Hour)
		f.entries = append(f.entries, added)
	}
}

func TestThePagesOfASearchHoldWhileTheBankChanges(t *testing.T) {
	for name, want := range map[string]struct {
		values map[string]string
		ids    []int64
	}{
		"newest first":            {nil, []int64{2, 4, 3, 1}},
		"newest first, hand-made": {map[string]string{paramSource: sourceHandMade}, []int64{2, 4, 3, 1}},
		"oldest first":            {map[string]string{paramOrder: orderOldest}, []int64{1, 3, 4, 2, 5, 6}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeBank{}
			for _, id := range []int64{1, 2, 3, 4} {
				fake.entries = append(fake.entries, sprite(id, "game/icons", ""))
			}
			fake.entries[1].CreatedAt = fake.entries[3].CreatedAt.Add(time.Second / 2)
			instance := served(t, fake)
			values := map[string]string{paramStatus: string(contracts.GalleryUnreviewed), paramLimit: "1"}
			maps.Copy(values, want.values)
			given := []int64{}
			for len(given) <= len(want.ids) {
				answer := answered[searchAnswer](t.Context(), t, instance, operationSearch, callOf(t, operationSearch, "", values))
				given = append(given, idsOf(answer.Entries)...)
				if answer.Next == nil {
					break
				}
				values[paramAfter] = *answer.Next
				fake.judgeAndAdd(given[len(given)-1])
			}
			if !slices.Equal(given, want.ids) {
				t.Errorf("the pages gave %v, want %v", given, want.ids)
			}
		})
	}
}

func TestASelectionIsReadUpTo50000Images(t *testing.T) {
	view := answered[contracts.GalleryOverview](t.Context(), t, served(t, &fakeBank{flood: 50_000}), operationOverview, callOf(t, operationOverview, "", nil))
	if view.Total != 50_000 {
		t.Errorf("%d images counted, want 50,000", view.Total)
	}
	_, err := served(t, &fakeBank{flood: 50_001}).Run(t.Context(), operationOverview, callOf(t, operationOverview, "", nil))
	if !errors.Is(err, ErrBankTooLarge) {
		t.Errorf("one image more: error = %v, want ErrBankTooLarge", err)
	}
}

func TestAPageTooHeavyIsAskedAgainWithFewerImages(t *testing.T) {
	fake := &fakeBank{lightest: 250}
	for id := range int64(600) {
		fake.entries = append(fake.entries, sprite(id+1, "game/heroes", "a knight"))
	}
	instance := served(t, fake)
	view := answered[contracts.GalleryOverview](t.Context(), t, instance, operationOverview, callOf(t, operationOverview, "", nil))
	if view.Total != 600 || fake.lists != 4 {
		t.Errorf("%d images in %d requests, want 600 in 4: one too heavy, then 250, 250 and 100", view.Total, fake.lists)
	}
	page := answered[searchAnswer](t.Context(), t, instance, operationSearch, callOf(t, operationSearch, "", map[string]string{paramLimit: "500"}))
	if len(page.Entries) != 250 || nextOf(&page) != cursorOf(&page.Entries[249]) {
		t.Errorf("%d images then %q, want 250 and where they stop", len(page.Entries), nextOf(&page))
	}
}

func TestAPageThatContradictsItselfIsRefused(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	for name, page := range map[string]map[string]any{
		"no entries":             {"total": 1, "next": nil},
		"a next without entries": {"entries": []entry{}, "total": 1, "next": "1.1"},
		"no total":               {"entries": []entry{}, "next": nil},
	} {
		fake.page = page
		if _, err := instance.Run(t.Context(), operationSearch, callOf(t, operationSearch, "", nil)); !errors.Is(err, ErrResponseInvalid) {
			t.Errorf("%s: error = %v, want ErrResponseInvalid", name, err)
		}
	}
}

func TestAPageThatGivesEveryImageHasNoNext(t *testing.T) {
	answer := answered[searchAnswer](t.Context(), t, served(t, gallery()), operationSearch, callOf(t, operationSearch, "", map[string]string{paramLimit: "5"}))
	if len(answer.Entries) != 5 || answer.Next != nil {
		t.Errorf("%d images then %q, want 5 and nothing after", len(answer.Entries), nextOf(&answer))
	}
}

func TestFindReadsEveryTextWithoutItsCase(t *testing.T) {
	fake := gallery()
	fake.entries[0].Generation.Negative = "blurry hands"
	fake.entries[1].Name = "ΟΔΟΣ"
	fake.entries[2].Name = "İstanbul"
	instance := served(t, fake)
	for find, want := range map[string]int64{"BLURRY": 5, "οδος": 4, "οδοσ": 4, "i\u0307stanbul": 3, "İSTANBUL": 3} {
		answer := answered[searchAnswer](t.Context(), t, instance, operationSearch, callOf(t, operationSearch, "", map[string]string{paramFind: find}))
		if got := idsOf(answer.Entries); !slices.Equal(got, []int64{want}) {
			t.Errorf("%q: %v, want %d alone", find, got, want)
		}
	}
}

func TestAnAnswerAbove64MiBIsRefused(t *testing.T) {
	fake := gallery()
	fake.padding = 64 << 20
	if _, err := served(t, fake).Run(t.Context(), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "5"})); !errors.Is(err, ErrResponseTooLarge) {
		t.Errorf("error = %v, want ErrResponseTooLarge", err)
	}
}

func TestContentGivesAnImageUpTo11MiB(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	call := callOf(t, operationContent, "", map[string]string{paramHash: hashOfID(5)})
	fake.images[hashOfID(5)] = make([]byte, 11<<20)
	if _, err := instance.Run(t.Context(), operationContent, call); err != nil {
		t.Errorf("11 MiB: %v", err)
	}
	fake.images[hashOfID(5)] = make([]byte, 11<<20+1)
	if _, err := instance.Run(t.Context(), operationContent, call); !errors.Is(err, contracts.ErrConnectorTooLarge) {
		t.Errorf("one byte more: error = %v, want ErrConnectorTooLarge", err)
	}
}

func TestSearchRefusesACursorItDidNotGive(t *testing.T) {
	instance := served(t, gallery())
	for _, cursor := range []string{"", "7", "a.1", "1.b", "1.0", "-1.1", "01.1", "1.+1", "1.1.1"} {
		for _, order := range []string{orderNewest, orderOldest} {
			values := map[string]string{paramOrder: order, paramAfter: cursor}
			_, err := instance.Run(t.Context(), operationSearch, callOf(t, operationSearch, "", values))
			if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != paramAfter {
				t.Errorf("%q, %s first: error = %v, want --after refused", cursor, order, err)
			}
		}
	}
}

func TestSearchRefusesAValueItCannotRead(t *testing.T) {
	instance := served(t, gallery())
	for param, values := range map[string]map[string]string{
		paramStatus:     {paramStatus: "approved"},
		paramRating:     {paramRating: "6"},
		paramLimit:      {paramLimit: "501"},
		paramOrder:      {paramOrder: "random"},
		paramSource:     {paramSource: "drawn"},
		paramCollection: {paramCollection: "icons"},
		paramProject:    {paramProject: "Game"},
		paramGenerator:  {paramGenerator: "pixel lab"},
		paramTag:        {paramTag: strings.Repeat("a", 65)},
	} {
		_, err := instance.Run(t.Context(), operationSearch, callOf(t, operationSearch, "", values))
		if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != param {
			t.Errorf("%v: error = %v, want --%s refused", values, err, param)
		}
	}
}

func TestShowGivesTheHistoryAndTheImagesOfTheSamePromptInTheProject(t *testing.T) {
	detail := answered[entryDetail](t.Context(), t, served(t, gallery()), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "5"}))
	if detail.Entry.ID != 5 || len(detail.Journal) != 1 || detail.Journal[0].After != "keep" || detail.Journal[0].Via != "mcp" {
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

func TestShowFindsTheSamePromptWhenItIsLongerThanASearch(t *testing.T) {
	prompt := "a" + strings.Repeat("é", 1000)
	fake := &fakeBank{entries: []entry{sprite(1, "game/heroes", prompt), sprite(2, "game/heroes", prompt+"!"), sprite(3, "game/heroes", prompt)}}
	detail := answered[entryDetail](t.Context(), t, served(t, fake), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "3"}))
	if near := idsOf(detail.Near); !slices.Equal(near, []int64{1}) {
		t.Errorf("near = %v, want 1 alone", near)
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

func TestContentRefusesAFileThatIsNotAnImage(t *testing.T) {
	fake := gallery()
	fake.kind = "text/html"
	_, err := served(t, fake).Run(t.Context(), operationContent, callOf(t, operationContent, "", map[string]string{paramHash: hashOfID(5)}))
	if !errors.Is(err, ErrResponseInvalid) {
		t.Errorf("error = %v, want ErrResponseInvalid", err)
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
	fake.reason = "the tag is empty"
	for _, status := range []int{http.StatusBadRequest, http.StatusTemporaryRedirect} {
		fake.status = status
		_, err := instance.Run(t.Context(), operationOverview, callOf(t, operationOverview, "", nil))
		if refused, isRefused := errors.AsType[*RefusalError](err); !isRefused || refused.Reason != fake.reason || refused.Status != status {
			t.Errorf("status %d: error = %v, want the reason of the bank", status, err)
		}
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
