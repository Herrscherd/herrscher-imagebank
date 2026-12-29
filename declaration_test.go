package imagebank

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
	"github.com/Herrscherd/herrscher-contracts/i18n"
	"github.com/Herrscherd/herrscher-contracts/i18n/i18ntest"
	"github.com/Herrscherd/herrscher-contracts/plugin"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

func TestTheConnectorPassesItsDeclarationCheck(t *testing.T) {
	conn := Connector()
	connectortest.CheckConnectorDeclarations(t, conn)
	if err := connector.ValidateFamily(conn.Family(), []string{"session", "agent"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyATriageIsProposedAndEveryWriteNamesItsLot(t *testing.T) {
	for _, spec := range Connector().Operations() {
		if spec.Proposable != (spec.Name == operationTriage) {
			t.Errorf("%s: proposable = %v", spec.Name, spec.Proposable)
		}
		scoped := false
		for _, param := range spec.Params {
			if param.OperatorOnly != (param.Name == paramAuthor) {
				t.Errorf("%s --%s: kept for the operator = %v", spec.Name, param.Name, param.OperatorOnly)
			}
			scoped = scoped || param.Role == connector.ParamScopedPath && param.Required
		}
		if scoped != (spec.Effect == contracts.EffectWrite) {
			t.Errorf("%s: effect %v with a required lot = %v", spec.Name, spec.Effect, scoped)
		}
	}
}

func TestTheInterfaceLoadsAndItsVerbIsDeclared(t *testing.T) {
	registered := pluginDeclaration()
	if err := plugin.ValidateUI(&registered); err != nil {
		t.Fatal(err)
	}
	bundle, err := plugin.LoadUI(&registered)
	if err != nil {
		t.Fatal(err)
	}
	verbs := []contracts.UIVerb{{Path: []string{Connector().Family(), "list"}, Owner: Kind, ReadOnly: true}}
	for _, spec := range Connector().Operations() {
		verbs = append(verbs, contracts.UIVerb{Path: []string{Connector().Family(), spec.Name}, Owner: Kind, ReadOnly: spec.Effect == contracts.EffectRead})
	}
	if err := bundle.CheckVerbs(verbs); err != nil {
		t.Fatal(err)
	}
	if writes := bundle.Declaration.Views[0].Root.Writes; !slices.Equal(writes, ui.GalleryWrites()) {
		t.Errorf("writes = %v, want all of %v: the bank answers each", writes, ui.GalleryWrites())
	}
}

func TestTheGalleryDrawsWhatTheBankAnswers(t *testing.T) {
	connectortest.CheckGallery(t, Connector(), ui.GalleryWrites()...)
	fake := gallery()
	fake.images[hashOfID(5)] = []byte(pngFile)
	instance := served(t, fake)
	values := map[string]map[string]string{
		operationSearch:  {paramLimit: "2"},
		operationShow:    {paramEntry: "5"},
		operationContent: {paramHash: hashOfID(5)},
	}
	for _, operation := range ui.GalleryReads() {
		name := string(operation)
		output, err := instance.Run(t.Context(), name, callOf(t, name, "", values[name]))
		if err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		connectortest.CheckGalleryAnswer(t, operation, output.Data)
	}
}

func TestTheGalleryDrawsAnImageWithNothingNear(t *testing.T) {
	output, err := served(t, gallery()).Run(t.Context(), operationShow, callOf(t, operationShow, "", map[string]string{paramEntry: "2"}))
	if err != nil {
		t.Fatal(err)
	}
	connectortest.CheckGalleryAnswer(t, ui.GalleryShowRead, output.Data)
}

func TestTheGalleryDrawsTheImageItAnnotated(t *testing.T) {
	values := map[string]string{paramEntry: "5", paramStatus: string(ui.GalleryKeep)}
	output, err := served(t, gallery()).Run(t.Context(), operationAnnotate, callOf(t, operationAnnotate, knightLot, values))
	if err != nil {
		t.Fatal(err)
	}
	connectortest.CheckGalleryAnswer(t, ui.GalleryAnnotateWrite, output.Data)
}

func TestTheGalleryDrawsAnEmptyBank(t *testing.T) {
	instance := served(t, &fakeBank{})
	for _, read := range []struct {
		operation ui.GalleryOperation
		values    map[string]string
	}{
		{operation: ui.GalleryOverviewRead},
		{operation: ui.GallerySearchRead, values: map[string]string{paramOrder: orderOldest}},
	} {
		name := string(read.operation)
		output, err := instance.Run(t.Context(), name, callOf(t, name, "", read.values))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		connectortest.CheckGalleryAnswer(t, read.operation, output.Data)
	}
}

func TestEveryTextIsWrittenInBothLanguages(t *testing.T) {
	i18ntest.Check(t, localeRoot{})
	catalog, err := i18n.NewCatalog(nil, localeRoot{})
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{keyRefused, keyValue, keyPartialTriage, keyWrittenUnread}
	for _, mapping := range messageMappings() {
		keys = append(keys, mapping.key)
	}
	for _, kind := range Connector().Kinds() {
		keys = append(keys, kind.Help)
		for _, setting := range kind.Settings {
			keys = append(keys, setting.Help)
		}
	}
	for _, spec := range Connector().Operations() {
		keys = append(keys, spec.Help)
		for _, param := range spec.Params {
			keys = append(keys, param.Help)
		}
	}
	declared, err := fs.ReadFile(uiRoot{}, ui.DeclarationFile)
	if err != nil {
		t.Fatal(err)
	}
	var declaration ui.Declaration
	if err := json.Unmarshal(declared, &declaration); err != nil {
		t.Fatal(err)
	}
	keys = append(keys, declaration.Rail[0].Label, declaration.Views[0].Title)
	for _, key := range keys {
		if !catalog.Has(key) {
			t.Errorf("the catalog lacks %s", key)
		}
	}
}

func TestATerminalReadsTheImagesOnePerLine(t *testing.T) {
	kept := sprite(5, "game/heroes", "a knight")
	kept.Annotation = annotation{Status: ui.GalleryKeep, Rating: 4, Tags: []string{"hud", "hero"}}
	total, next := 2, cursorOf(&kept)
	line := strings.Join([]string{"#5", "game/heroes", "sprite-5", "64x64", "keep", "4/5", "hud,hero", hashOfID(5)}, columnGap)
	for lastLine, answer := range map[string]searchAnswer{
		"images.search.more " + next: {Entries: []entry{kept}, Total: &total, Next: &next},
		"images.search.next " + next: {Entries: []entry{kept}, Next: &next},
	} {
		data, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		text, err := searchText(connector.TextView{Data: data, Text: func(key string, params map[string]any) string {
			return fmt.Sprint(key, " ", params["Next"])
		}})
		if err != nil {
			t.Fatal(err)
		}
		if want := line + "\n" + lastLine; text != want {
			t.Errorf("text = %q, want %q", text, want)
		}
	}
}

func TestATerminalReadsWhichWayAChangeCame(t *testing.T) {
	data, err := json.Marshal(entryDetail{Entry: sprite(5, "game/heroes", ""), Journal: []journalRow{
		{At: "2026-12-22T10:00:00Z", Actor: "shan", Field: "status", Before: "unsorted", After: "keep", Via: "mcp"},
		{At: "2026-12-21T10:00:00Z", Actor: "shan", Field: "rating", Before: "3", After: "4"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := detailText(connector.TextView{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		strings.Join([]string{"2026-12-22T10:00:00Z", "shan", "status", "unsorted -> keep", "mcp"}, columnGap),
		strings.Join([]string{"2026-12-21T10:00:00Z", "shan", "rating", "3 -> 4"}, columnGap),
	}
	if lines := strings.Split(text, "\n"); !slices.Equal(lines[len(lines)-len(want):], want) {
		t.Errorf("history = %q, want %q", lines, want)
	}
}
