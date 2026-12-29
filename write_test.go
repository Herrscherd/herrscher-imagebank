package imagebank

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const knightLot = "game/heroes"

func TestAnnotateWritesOnlyWhatTheCallNames(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	answered[entryDetail](t.Context(), t, instance, operationAnnotate, callOf(t, operationAnnotate, knightLot, map[string]string{
		paramEntry: "5", paramStatus: "maybe", paramRating: "0", paramNote: "", paramTag: "hero", paramUntag: "old",
	}))
	if len(fake.writes) != 1 {
		t.Fatalf("%d writes, want 1", len(fake.writes))
	}
	write := fake.writes[0]
	change, err := json.Marshal(write.change)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"status":"maybe","rating":0,"note":"","tags_add":["hero"],"tags_remove":["old"]}`; string(change) != want {
		t.Errorf("change = %s, want %s", change, want)
	}
	if write.path != "/v1/entries/5/annotation" || write.client != clientName || write.actor != defaultOwner {
		t.Errorf("write = %+v", write)
	}
}

func TestAWriteOutsideItsLotWritesNothing(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	calls := map[string]connector.OperationCall{
		operationAnnotate: callOf(t, operationAnnotate, knightLot, map[string]string{paramEntry: "3", paramStatus: "keep"}),
		operationTriage:   callOf(t, operationTriage, knightLot, map[string]string{paramChanges: `[{"id":5,"status":"keep"},{"id":3,"status":"keep"}]`}),
	}
	for operation, call := range calls {
		if _, err := instance.Run(t.Context(), operation, call); !errors.Is(err, ErrOutsideLot) {
			t.Errorf("%s: error = %v, want the image refused", operation, err)
		}
	}
	if len(fake.writes) != 0 {
		t.Errorf("writes = %+v, want none", fake.writes)
	}
}

func TestStoreKeepsHowASessionMadeTheImage(t *testing.T) {
	fake := gallery()
	ctx := contracts.WithPrincipal(t.Context(), "session:pixel")
	stored := answered[entry](ctx, t, served(t, fake), operationStore, callOf(t, operationStore, knightLot, map[string]string{
		paramName: "knight", paramGenerator: "pixellab", paramPrompt: "a knight", paramSeed: "-7", paramSize: "64",
	}))
	if stored.lot() != knightLot || stored.Name != "knight" {
		t.Errorf("stored = %+v", stored)
	}
	write := fake.writes[0]
	made := write.form.Generation
	if string(write.image) != pngFile || write.actor != "agent:pixel" || made == nil || *made.Seed != -7 || *made.Size != 64 {
		t.Fatalf("write = %+v, generation %+v", write, made)
	}
	if session := string(stored.Generation.Options[optionSession]); session != `"pixel"` {
		t.Errorf("the bank gives back %q as the session", session)
	}
}

func TestStoreNamesAnImageLeftWithoutAName(t *testing.T) {
	fake := gallery()
	stored := answered[entry](t.Context(), t, served(t, fake), operationStore, callOf(t, operationStore, knightLot, nil))
	if !strings.HasPrefix(stored.Name, "image-") || fake.writes[0].form.Generation != nil {
		t.Errorf("stored = %+v with %+v, want a name and no generation", stored, fake.writes[0].form)
	}
}

func TestStoreRefusesAPromptWithoutItsGenerator(t *testing.T) {
	_, err := served(t, gallery()).Run(t.Context(), operationStore, callOf(t, operationStore, knightLot, map[string]string{paramPrompt: "a knight"}))
	if !errors.Is(err, ErrGeneratorMissing) {
		t.Errorf("error = %v", err)
	}
}

func TestAWriteTheBankWouldRefuseIsNeverSent(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	tooLong := strings.Repeat("a", 65_537)
	for _, refused := range []struct {
		operation string
		lot       string
		param     string
		values    map[string]string
	}{
		{operationAnnotate, knightLot, paramTag, map[string]string{paramEntry: "5", paramTag: "Red Knight"}},
		{operationAnnotate, knightLot, paramUntag, map[string]string{paramEntry: "5", paramUntag: ""}},
		{operationAnnotate, knightLot, paramNote, map[string]string{paramEntry: "5", paramNote: tooLong}},
		{operationStore, "Game/heroes", paramLot, nil},
		{operationStore, "game/-heroes", paramLot, nil},
		{operationStore, knightLot, paramGenerator, map[string]string{paramGenerator: "Pixel Lab"}},
		{operationStore, knightLot, paramPrompt, map[string]string{paramGenerator: "pixellab", paramPrompt: tooLong}},
		{operationStore, knightLot, paramNegative, map[string]string{paramGenerator: "pixellab", paramNegative: tooLong}},
		{operationStore, knightLot, paramSize, map[string]string{paramGenerator: "pixellab", paramSize: "0"}},
	} {
		_, err := instance.Run(t.Context(), refused.operation, callOf(t, refused.operation, refused.lot, refused.values))
		if value, isValue := errors.AsType[*ValueError](err); !isValue || value.Param != refused.param {
			t.Errorf("%s: error = %v, want --%s refused", refused.operation, err, refused.param)
		}
	}
	if len(fake.writes) != 0 {
		t.Errorf("writes = %+v, want none", fake.writes)
	}
}

func TestTriageKeepsANoteThatIsAlreadyThere(t *testing.T) {
	fake := gallery()
	fake.entries[0].Annotation.Note = "mine"
	answer := answered[triageAnswer](t.Context(), t, served(t, fake), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":5,"status":"keep","reason":"sharp"},{"id":4,"status":"reject","reason":" blurry ","tags":["redo"]}]`,
	}))
	if want := (triageAnswer{Lot: knightLot, Changed: 2, Counts: ui.GalleryCounts{Keep: 1, Reject: 1}}); answer != want {
		t.Errorf("answer = %+v, want %+v", answer, want)
	}
	if held := fake.entries[0].Annotation; held.Note != "mine" || held.Status != ui.GalleryKeep {
		t.Errorf("first annotation = %+v, want the note of the owner and the verdict of the triage", held)
	}
	if held := fake.entries[1].Annotation; held.Note != "blurry" || !slices.Equal(held.Tags, []string{"redo"}) {
		t.Errorf("second annotation = %+v, want the reason as its note", held)
	}
	change, err := json.Marshal(fake.writes[1].change)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"status":"reject","note_if_empty":"blurry","tags_add":["redo"]}`; string(change) != want {
		t.Errorf("change = %s, want %s", change, want)
	}
}

func TestATriageIsSignedByItsAuthorAndASessionCannotBorrowAName(t *testing.T) {
	for principal, want := range map[string]string{
		"local": "agent:pixel-art", "device:phone": "agent:pixel-art", "session:nova": "agent:nova", "discord:42": "discord:42",
	} {
		fake := gallery()
		ctx := contracts.WithPrincipal(t.Context(), principal)
		answered[triageAnswer](ctx, t, served(t, fake), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
			paramChanges: `[{"id":5,"status":"keep"}]`, paramAuthor: "pixel art",
		}))
		if got := fake.writes[0].actor; got != want {
			t.Errorf("%s: actor = %q, want %q", principal, got, want)
		}
	}
}

func TestATriageSignedByNobodyIsRefused(t *testing.T) {
	fake := gallery()
	_, err := served(t, fake).Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":5,"status":"keep"}]`, paramAuthor: "",
	}))
	if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != paramAuthor || len(fake.writes) != 0 {
		t.Errorf("error = %v with %d writes, want --author refused", err, len(fake.writes))
	}
}

func TestStoreRefusesANameTheLotAlreadyHolds(t *testing.T) {
	fake := gallery()
	_, err := served(t, fake).Run(t.Context(), operationStore, callOf(t, operationStore, knightLot, map[string]string{paramName: "Sprite-5"}))
	if !errors.Is(err, ErrNameTaken) || len(fake.writes) != 0 {
		t.Errorf("error = %v with %d writes, want the name refused", err, len(fake.writes))
	}
}

func TestStoreRefusesANameTheBankDoesNotTake(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	for _, name := range []string{"red\r\nknight", "red\u202eknight", "red/knight", " knight", strings.Repeat("é", 201)} {
		_, err := instance.Run(t.Context(), operationStore, callOf(t, operationStore, knightLot, map[string]string{paramName: name}))
		if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != paramName {
			t.Errorf("%q: error = %v, want --name refused", name, err)
		}
	}
	if len(fake.writes) != 0 {
		t.Errorf("writes = %+v, want none", fake.writes)
	}
	for _, name := range []string{strings.Repeat("é", 200), "نامه\u200cای"} {
		if stored := answered[entry](t.Context(), t, instance, operationStore, callOf(t, operationStore, knightLot, map[string]string{paramName: name})); stored.Name != name {
			t.Errorf("stored as %q, want %q", stored.Name, name)
		}
	}
}

func TestStoreRefusesAFileThatIsNotAnImage(t *testing.T) {
	call := callOf(t, operationStore, knightLot, nil)
	call.Sources[paramFile] = strings.NewReader("a letter")
	if _, err := served(t, gallery()).Run(t.Context(), operationStore, call); !errors.Is(err, ErrImageFormat) {
		t.Errorf("error = %v, want ErrImageFormat", err)
	}
}

type endlessFile struct{}

func (endlessFile) Read(into []byte) (int, error) {
	clear(into)
	return len(into), nil
}

func TestStoreTakesAFileUpTo32MiB(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	call := callOf(t, operationStore, knightLot, nil)
	call.Sources[paramFile] = io.Reader(endlessFile{})
	if _, err := instance.Run(t.Context(), operationStore, call); !errors.Is(err, connector.ErrTooLarge) {
		t.Errorf("an endless file: error = %v, want it too large", err)
	}
	call = callOf(t, operationStore, knightLot, nil)
	call.MaxBytes = 32 << 20
	call.Sources[paramFile] = io.LimitReader(io.MultiReader(strings.NewReader(pngFile), endlessFile{}), call.MaxBytes)
	if _, err := instance.Run(t.Context(), operationStore, call); err != nil || len(fake.writes) != 1 {
		t.Errorf("a file of 32 MiB: error = %v with %d writes, want it stored", err, len(fake.writes))
	}
	call = callOf(t, operationStore, knightLot, nil)
	call.MaxBytes = 32<<20 + 1
	if _, err := instance.Run(t.Context(), operationStore, call); !errors.Is(err, connector.ErrTooLarge) {
		t.Errorf("a cap above 32 MiB: error = %v, want it refused", err)
	}
	if len(fake.writes) != 1 {
		t.Errorf("%d writes, want the file of 32 MiB alone", len(fake.writes))
	}
}

func TestTriageKeepsANoteWrittenWhileItRuns(t *testing.T) {
	fake := gallery()
	fake.written = func() {
		fake.entries[1].Annotation.Note = "mine"
		fake.written = nil
	}
	answered[triageAnswer](t.Context(), t, served(t, fake), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":5,"status":"keep"},{"id":4,"status":"reject","reason":"blurry"}]`,
	}))
	if held := fake.entries[1].Annotation; held.Note != "mine" || held.Status != ui.GalleryReject {
		t.Errorf("annotation = %+v, want the note of the owner and the verdict of the triage", held)
	}
}

func TestAWriteThatReachedTheBankIsNeverReportedUnsent(t *testing.T) {
	for name, want := range map[string]struct {
		fake      fakeBank
		operation string
		values    map[string]string
		isPartial bool
		cause     error
		key       string
	}{
		"a triage whose bank leaves after one image": {
			fakeBank{leaving: true}, operationTriage, map[string]string{paramChanges: `[{"id":5,"status":"keep"},{"id":4,"status":"keep"}]`}, true, ErrBankUnreachable, keyPartialTriage,
		},
		"a triage whose second answer is cut": {
			fakeBank{cutAt: 2}, operationTriage, map[string]string{paramChanges: `[{"id":5,"status":"keep"},{"id":4,"status":"keep"}]`}, true, ErrBankUnreachable, keyPartialTriage,
		},
		"a triage whose first answer is cut": {
			fakeBank{cutAt: 1}, operationTriage, map[string]string{paramChanges: `[{"id":5,"status":"keep"}]`}, false, ErrBankUnreachable, "images.error.unreachable",
		},
		"an annotation whose bank leaves": {
			fakeBank{leaving: true}, operationAnnotate, map[string]string{paramEntry: "5", paramStatus: "keep"}, false, ErrWrittenUnread, keyWrittenUnread,
		},
		"an annotation whose answer is cut": {
			fakeBank{cutAt: 1}, operationAnnotate, map[string]string{paramEntry: "5", paramStatus: "keep"}, false, ErrBankUnreachable, "images.error.unreachable",
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := want.fake
			fake.entries = gallery().entries
			_, err := served(t, &fake).Run(t.Context(), want.operation, callOf(t, want.operation, knightLot, want.values))
			if !errors.Is(err, want.cause) || errors.Is(err, connector.ErrUnsent) {
				t.Errorf("error = %v, want %v and never that nothing was sent", err, want.cause)
			}
			if partial, isPartial := errors.AsType[*PartialTriageError](err); isPartial != want.isPartial || isPartial && partial.Written != 1 {
				t.Errorf("error = %v, partial %t, want %t with 1 image", err, isPartial, want.isPartial)
			}
			if message, isMessage := errors.AsType[*messageError](err); !isMessage || message.key != want.key {
				t.Errorf("message = %+v, want %s", message, want.key)
			}
		})
	}
}

func TestATriageRefusedAtItsFirstImageIsNotPartial(t *testing.T) {
	fake := gallery()
	fake.refuseAt = 1
	_, err := served(t, fake).Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{paramChanges: `[{"id":5,"status":"keep"}]`}))
	if _, isPartial := errors.AsType[*PartialTriageError](err); isPartial || !errors.Is(err, ErrBankBusy) {
		t.Errorf("error = %v, want the bank busy and nothing written", err)
	}
}

func TestATriageStoppedHalfwaySaysHowFarItWent(t *testing.T) {
	fake := gallery()
	fake.refuseAt = 2
	_, err := served(t, fake).Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":5,"status":"keep"},{"id":4,"status":"keep"}]`,
	}))
	partial, isPartial := errors.AsType[*PartialTriageError](err)
	if !isPartial || partial.Written != 1 || partial.Asked != 2 || !errors.Is(err, ErrBankBusy) {
		t.Fatalf("error = %v, want 1 of 2 written and the bank busy", err)
	}
	shown := map[string]any{"Written": 1, "Asked": 2, "Cause": partial.Cause.Error()}
	if message, isMessage := errors.AsType[*messageError](err); !isMessage || message.key != keyPartialTriage || !maps.Equal(message.params, shown) {
		t.Errorf("message = %+v, want %v", message, shown)
	}
}

func keepAll(images int) string {
	changes := make([]string, 0, images)
	for id := range images {
		changes = append(changes, fmt.Sprintf(`{"id":%d,"status":"keep"}`, id+1))
	}
	return "[" + strings.Join(changes, ",") + "]"
}

func numbered(count int) []string {
	names := make([]string, 0, count)
	for number := range count {
		names = append(names, fmt.Sprintf("tag-%d", number))
	}
	return names
}

func TestATagAnImageAlreadyHoldsTakesNoRoom(t *testing.T) {
	fake := gallery()
	fake.entries[1].Annotation.Tags = numbered(1024)
	answered[triageAnswer](t.Context(), t, served(t, fake), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":4,"status":"keep","tags":["tag-7"]}]`,
	}))
	if held := fake.entries[1].Annotation; held.Status != ui.GalleryKeep || len(held.Tags) != 1024 {
		t.Errorf("status %s with %d tags, want keep with 1024", held.Status, len(held.Tags))
	}
}

func TestTriageRefusesChangesItCannotApply(t *testing.T) {
	fake := gallery()
	fake.entries[1].Annotation.Tags = numbered(1024)
	instance := served(t, fake)
	if _, err := instance.Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{paramChanges: "[]"})); !errors.Is(err, ErrNothingToChange) {
		t.Errorf("no change: error = %v, want ErrNothingToChange", err)
	}
	for name, changes := range map[string]string{
		"not JSON": "keep 5", "unreviewed": `[{"id":5,"status":"unreviewed"}]`,
		"no verdict": `[{"id":5}]`, "twice the same image": `[{"id":5,"status":"keep"},{"id":5,"status":"reject"}]`,
		"too many": keepAll(maxChanges + 1), "a second list": `[{"id":5,"status":"keep"}] []`,
		"a field that is not read":      `[{"id":5,"status":"keep","note":"sharp"}]`,
		"a tag that is not one":         `[{"id":2,"status":"keep"},{"id":5,"status":"keep","tags":["Red Knight"]}]`,
		"a reason above 64 KiB":         `[{"id":5,"status":"keep"},{"id":4,"status":"keep","reason":"` + strings.Repeat("a", 65_537) + `"}]`,
		"more than 256 tags":            `[{"id":5,"status":"keep","tags":["` + strings.Join(numbered(257), `","`) + `"]}]`,
		"more tags than an image holds": `[{"id":5,"status":"keep"},{"id":4,"status":"keep","tags":["one-more"]}]`,
	} {
		_, err := instance.Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{paramChanges: changes}))
		if refused, isValue := errors.AsType[*ValueError](err); !isValue || refused.Param != paramChanges {
			t.Errorf("%s: error = %v, want --changes refused", name, err)
		}
	}
	if len(fake.writes) != 0 {
		t.Errorf("writes = %+v, want none", fake.writes)
	}
}
