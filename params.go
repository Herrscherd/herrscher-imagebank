package imagebank

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const (
	paramBank       = "bank"
	paramLot        = "lot"
	paramProject    = "project"
	paramCollection = "collection"
	paramStatus     = "status"
	paramRating     = "rating"
	paramGenerator  = "generator"
	paramSource     = "source"
	paramTag        = "tag"
	paramUntag      = "untag"
	paramNote       = "note"
	paramFind       = "find"
	paramOrder      = "order"
	paramLimit      = "limit"
	paramAfter      = "after"
	paramEntry      = "entry"
	paramHash       = "hash"
	paramTo         = "to"
	paramFile       = "file"
	paramName       = "name"
	paramModel      = "model"
	paramPrompt     = "prompt"
	paramNegative   = "negative"
	paramSeed       = "seed"
	paramSize       = "size"
	paramChanges    = "changes"
	paramSummary    = "summary"
	paramSteps      = "steps"
	paramAuthor     = "author"

	maxRating   = 5
	hashLength  = 64
	sizeBits    = 32
	decimalBase = 10
	wideBits    = 64

	maxSlugLength      = 64
	maxTextBytes       = 64 << 10
	maxTagsPerChange   = 256
	maxTagsPerImage    = 1024
	slugLetters        = "abcdefghijklmnopqrstuvwxyz0123456789"
	slugLettersAndMark = slugLetters + "-_."
)

// ValueError reports a parameter whose value the operation does not take.
type ValueError struct {
	Param string
}

func (e *ValueError) Error() string {
	return fmt.Sprintf("--%s holds a value this operation does not take", e.Param)
}

func parseVerdict(raw string) (ui.GalleryVerdict, error) {
	switch status := ui.GalleryVerdict(raw); status {
	case ui.GalleryUnreviewed, ui.GalleryKeep, ui.GalleryMaybe, ui.GalleryReject:
		return status, nil
	}
	return "", &ValueError{Param: paramStatus}
}

func numberOf(call connector.OperationCall, name string, fallback, lowest, highest int) (int, error) {
	raw, given := call.Value(name)
	if !given {
		return fallback, nil
	}
	number, err := strconv.Atoi(raw)
	if err != nil || number < lowest || number > highest {
		return 0, &ValueError{Param: name}
	}
	return number, nil
}

func entryIDOf(call connector.OperationCall) (int64, error) {
	raw, _ := call.Value(paramEntry)
	number, err := strconv.ParseInt(raw, decimalBase, wideBits)
	if err != nil || number <= 0 {
		return 0, &ValueError{Param: paramEntry}
	}
	return number, nil
}

func hashOf(call connector.OperationCall) (string, error) {
	hash, _ := call.Value(paramHash)
	if len(hash) != hashLength || strings.Trim(hash, "0123456789abcdef") != "" {
		return "", &ValueError{Param: paramHash}
	}
	return hash, nil
}

func isSlug(name string) bool {
	return name != "" && len(name) <= maxSlugLength &&
		strings.Contains(slugLetters, name[:1]) && strings.Trim(name, slugLettersAndMark) == ""
}

func slugOf(call connector.OperationCall, name string) (string, error) {
	value, given := call.Value(name)
	if given && value != "" && !isSlug(value) {
		return "", &ValueError{Param: name}
	}
	return value, nil
}

func textOf(call connector.OperationCall, name string) (string, error) {
	value, _ := call.Value(name)
	if len(value) > maxTextBytes {
		return "", &ValueError{Param: name}
	}
	return value, nil
}

func tagsOf(call connector.OperationCall, name string) ([]string, error) {
	tag, given := call.Value(name)
	if !given {
		return []string{}, nil
	}
	if !isSlug(tag) {
		return nil, &ValueError{Param: name}
	}
	return []string{tag}, nil
}

type lot struct {
	project    string
	collection string
}

func lotOf(call connector.OperationCall) (lot, error) {
	project, collection, split := strings.Cut(call.Path(paramLot).String(), "/")
	if !split || !isSlug(project) || !isSlug(collection) {
		return lot{}, &ValueError{Param: paramLot}
	}
	return lot{project: project, collection: collection}, nil
}

func (l lot) String() string {
	return l.project + "/" + l.collection
}
