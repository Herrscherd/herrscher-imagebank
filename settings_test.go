package imagebank

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheSocketIsFoundWhereTheBankPutsIt(t *testing.T) {
	root := t.TempDir()
	home := func() (string, error) { return filepath.Join(root, "home"), nil }
	cases := map[string]struct {
		setting string
		env     map[string]string
		want    string
	}{
		"the setting wins":      {filepath.Join(root, "a.sock"), map[string]string{"IMAGEBANK_DATA": root}, filepath.Join(root, "a.sock")},
		"the bank folder":       {"", map[string]string{"IMAGEBANK_DATA": root, "XDG_DATA_HOME": root}, filepath.Join(root, bankSocketName)},
		"the data folder":       {"", map[string]string{"XDG_DATA_HOME": root}, filepath.Join(root, "imagebank", bankSocketName)},
		"a relative XDG folder": {"", map[string]string{"XDG_DATA_HOME": "data"}, filepath.Join(root, "home", ".local", "share", "imagebank", bankSocketName)},
	}
	for name, want := range cases {
		got, err := bankSocket(want.setting, func(key string) string { return want.env[key] }, home)
		if err != nil || got != want.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want.want)
		}
	}
	if _, err := bankSocket("imagebank.sock", func(string) string { return "" }, home); !errors.Is(err, ErrSocketSetting) {
		t.Errorf("a relative socket: %v", err)
	}
}

func TestTheOwnerCannotPassForAnAgent(t *testing.T) {
	for _, name := range []string{"agent:pixel", "Shan B", "é", strings.Repeat("a", maxActorName+1)} {
		if _, err := bankOwner(name); !errors.Is(err, ErrOwnerSetting) {
			t.Errorf("%q: %v, want it refused", name, err)
		}
	}
}

func TestTheJournalNamesWhoeverRunsTheCall(t *testing.T) {
	for principal, want := range map[string]string{
		"": "shan", "local": "shan", "device:phone": "shan",
		"session:pixel": "agent:pixel", "session:forêt noire": "agent:for-t-noire", "discord:42": "discord:42",
		"session:" + strings.Repeat("a", 65): "agent:" + strings.Repeat("a", 64),
	} {
		if got := actorOf(principal, "shan"); got != want {
			t.Errorf("%q: %q, want %q", principal, got, want)
		}
	}
}
