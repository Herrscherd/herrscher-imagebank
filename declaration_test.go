package imagebank

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
	"github.com/Herrscherd/herrscher-contracts/i18n"
	"github.com/Herrscherd/herrscher-contracts/i18n/i18ntest"
)

func TestTheConnectorPassesItsDeclarationCheck(t *testing.T) {
	connector := Connector()
	connectortest.CheckConnectorDeclarations(t, connector)
	if err := contracts.ValidateFamily(connector.Family(), []string{"session", "agent"}, nil); err != nil {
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
			scoped = scoped || param.Role == contracts.ParamScopedPath && param.Required
		}
		if scoped != (spec.Effect == contracts.EffectWrite) {
			t.Errorf("%s: effect %v with a required lot = %v", spec.Name, spec.Effect, scoped)
		}
	}
}

func TestTheInterfaceLoadsAndItsVerbIsDeclared(t *testing.T) {
	plugin := pluginDeclaration()
	if err := contracts.ValidateUI(&plugin); err != nil {
		t.Fatal(err)
	}
	bundle, err := contracts.LoadUI(&plugin)
	if err != nil {
		t.Fatal(err)
	}
	if err := bundle.CheckVerbs([]contracts.UIVerb{{Path: []string{Connector().Family(), "list"}, Owner: Kind, ReadOnly: true}}); err != nil {
		t.Fatal(err)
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
	declared, err := fs.ReadFile(uiRoot{}, contracts.UIDeclarationFile)
	if err != nil {
		t.Fatal(err)
	}
	var declaration contracts.UIDeclaration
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
	kept.Annotation = annotation{Status: verdictKeep, Rating: 4, Tags: []string{"hud", "hero"}}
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
		text, err := searchText(contracts.TextView{Data: data, Text: func(key string, params map[string]any) string {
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
