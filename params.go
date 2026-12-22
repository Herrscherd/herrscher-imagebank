package imagebank

import (
	"fmt"
	"strconv"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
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
	paramOffset     = "offset"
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
)

// ValueError reports a parameter whose value the operation does not take.
type ValueError struct {
	Param string
}

func (e *ValueError) Error() string {
	return fmt.Sprintf("--%s holds a value this operation does not take", e.Param)
}

func parseVerdict(raw string) (verdict, error) {
	switch status := verdict(raw); status {
	case verdictUnreviewed, verdictKeep, verdictMaybe, verdictReject:
		return status, nil
	}
	return "", &ValueError{Param: paramStatus}
}

func numberOf(call contracts.OperationCall, name string, fallback, lowest, highest int) (int, error) {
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

func entryIDOf(call contracts.OperationCall) (int64, error) {
	raw, _ := call.Value(paramEntry)
	number, err := strconv.ParseInt(raw, decimalBase, wideBits)
	if err != nil || number <= 0 {
		return 0, &ValueError{Param: paramEntry}
	}
	return number, nil
}

func hashOf(call contracts.OperationCall) (string, error) {
	hash, _ := call.Value(paramHash)
	if len(hash) != hashLength || strings.Trim(hash, "0123456789abcdef") != "" {
		return "", &ValueError{Param: paramHash}
	}
	return hash, nil
}

type lot struct {
	project    string
	collection string
}

func lotOf(call contracts.OperationCall) (lot, error) {
	project, collection, split := strings.Cut(call.Path(paramLot).String(), "/")
	if !split || project == "" || collection == "" || strings.Contains(collection, "/") {
		return lot{}, &ValueError{Param: paramLot}
	}
	return lot{project: project, collection: collection}, nil
}

func (l lot) String() string {
	return l.project + "/" + l.collection
}
