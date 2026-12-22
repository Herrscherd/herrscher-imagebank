package imagebank

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	// Family is the first word of the connector's verbs.
	Family = "images"

	settingSocket  = "socket"
	settingOwner   = "owner"
	bankSocketName = "imagebank.sock"
	bankFolderName = "imagebank"
	defaultOwner   = "owner"
	sessionPrefix  = "session:"
	devicePrefix   = "device:"
	localPrincipal = "local"
	agentPrefix    = "agent:"
	maxActorName   = 64
)

var (
	// ErrSocketSetting reports a socket setting that is not an absolute path.
	ErrSocketSetting = errors.New("the socket setting is not an absolute path")
	// ErrOwnerSetting reports an owner setting the journal of the bank cannot record.
	ErrOwnerSetting = errors.New("the owner setting is not a name the journal can record")
	// ErrNoBankFolder reports that no bank folder can be named: the machine tells no home folder and the socket setting is empty.
	ErrNoBankFolder = errors.New("the bank folder is unknown: set the socket of the bank")
)

func bankSocket(setting string, env func(string) string, home func() (string, error)) (string, error) {
	if setting != "" {
		if !filepath.IsAbs(setting) {
			return "", ErrSocketSetting
		}
		return filepath.Clean(setting), nil
	}
	if folder := env("IMAGEBANK_DATA"); folder != "" {
		return filepath.Join(folder, bankSocketName), nil
	}
	if data := env("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, bankFolderName, bankSocketName), nil
	}
	folder, err := home()
	if err != nil {
		return "", ErrNoBankFolder
	}
	return filepath.Join(folder, ".local", "share", bankFolderName, bankSocketName), nil
}

func bankOwner(setting string) (string, error) {
	if setting == "" {
		return defaultOwner, nil
	}
	if !recordableName(setting) || strings.HasPrefix(setting, agentPrefix) {
		return "", ErrOwnerSetting
	}
	return setting, nil
}

func recordableName(name string) bool {
	return name != "" && len(name) <= maxActorName && !strings.ContainsFunc(name, hiddenFromJournal)
}

func hiddenFromJournal(char rune) bool {
	return char <= ' ' || char > '~'
}

func actorOf(principal, owner string) string {
	if session, isSession := strings.CutPrefix(principal, sessionPrefix); isSession {
		return agentPrefix + journalLabel(session)
	}
	if principal == "" || principal == localPrincipal || strings.HasPrefix(principal, devicePrefix) {
		return owner
	}
	return journalLabel(principal)
}

func speaksForTheOwner(principal string) bool {
	return !strings.HasPrefix(principal, sessionPrefix)
}

func journalLabel(name string) string {
	label := strings.Map(func(char rune) rune {
		if hiddenFromJournal(char) {
			return '-'
		}
		return char
	}, name)
	return label[:min(len(label), maxActorName)]
}

func connectionOf(config contracts.ConnectorConfig) (*bank, error) {
	socket, err := bankSocket(config.Settings.Get(settingSocket), os.Getenv, os.UserHomeDir)
	if err != nil {
		return nil, withMessage(err)
	}
	owner, err := bankOwner(config.Settings.Get(settingOwner))
	if err != nil {
		return nil, withMessage(err)
	}
	return newBank(socket, owner), nil
}
