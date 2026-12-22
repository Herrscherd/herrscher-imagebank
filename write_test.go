package imagebank

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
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
	calls := map[string]contracts.OperationCall{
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

func TestTriageKeepsANoteThatIsAlreadyThere(t *testing.T) {
	fake := gallery()
	fake.entries[0].Annotation.Note = "mine"
	answer := answered[triageAnswer](t.Context(), t, served(t, fake), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{
		paramChanges: `[{"id":5,"status":"keep","reason":"sharp"},{"id":4,"status":"reject","reason":"blurry","tags":["redo"]}]`,
	}))
	if want := (triageAnswer{Lot: knightLot, Changed: 2, Counts: verdictCounts{Keep: 1, Reject: 1}}); answer != want {
		t.Errorf("answer = %+v, want %+v", answer, want)
	}
	if fake.writes[0].change.Note != nil {
		t.Errorf("the note of the owner was replaced by %q", *fake.writes[0].change.Note)
	}
	second := fake.writes[1].change
	if second.Note == nil || *second.Note != "blurry" || !slices.Equal(second.TagsAdd, []string{"redo"}) {
		t.Errorf("second change = %+v", second)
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
	_, err := served(t, fake).Run(t.Context(), operationStore, callOf(t, operationStore, knightLot, map[string]string{paramName: "sprite-5"}))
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
	longest := strings.Repeat("é", 200)
	if stored := answered[entry](t.Context(), t, instance, operationStore, callOf(t, operationStore, knightLot, map[string]string{paramName: longest})); stored.Name != longest {
		t.Errorf("stored as %q, want the 200 characters given", stored.Name)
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
	if _, err := instance.Run(t.Context(), operationStore, call); !errors.Is(err, contracts.ErrConnectorTooLarge) {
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
	if _, err := instance.Run(t.Context(), operationStore, call); !errors.Is(err, contracts.ErrConnectorTooLarge) {
		t.Errorf("a cap above 32 MiB: error = %v, want it refused", err)
	}
	if len(fake.writes) != 1 {
		t.Errorf("%d writes, want the file of 32 MiB alone", len(fake.writes))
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
		t.Errorf("error = %v, want 1 of 2 written and the bank busy", err)
	}
}

func keepAll(images int) string {
	changes := make([]string, 0, images)
	for id := range images {
		changes = append(changes, fmt.Sprintf(`{"id":%d,"status":"keep"}`, id+1))
	}
	return "[" + strings.Join(changes, ",") + "]"
}

func TestTriageRefusesChangesItCannotApply(t *testing.T) {
	fake := gallery()
	instance := served(t, fake)
	if _, err := instance.Run(t.Context(), operationTriage, callOf(t, operationTriage, knightLot, map[string]string{paramChanges: "[]"})); !errors.Is(err, ErrNothingToChange) {
		t.Errorf("no change: error = %v, want ErrNothingToChange", err)
	}
	for name, changes := range map[string]string{
		"not JSON": "keep 5", "unreviewed": `[{"id":5,"status":"unreviewed"}]`,
		"no verdict": `[{"id":5}]`, "twice the same image": `[{"id":5,"status":"keep"},{"id":5,"status":"reject"}]`,
		"too many": keepAll(maxChanges + 1),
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
