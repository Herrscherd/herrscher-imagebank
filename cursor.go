package imagebank

import (
	"cmp"
	"strconv"
	"strings"
)

type position struct {
	millis int64
	id     int64
}

func (e *entry) position() position {
	return position{millis: e.CreatedAt.UnixMilli(), id: e.ID}
}

func parsePosition(raw string) (position, error) {
	millis, digits, _ := strings.Cut(raw, ".")
	createdAt, millisErr := strconv.ParseInt(millis, decimalBase, wideBits)
	number, idErr := strconv.ParseInt(digits, decimalBase, wideBits)
	parsed := position{millis: createdAt, id: number}
	if millisErr != nil || idErr != nil || createdAt < 0 || number <= 0 || parsed.String() != raw {
		return position{}, &ValueError{Param: paramAfter}
	}
	return parsed, nil
}

func (p position) String() string {
	return strconv.FormatInt(p.millis, decimalBase) + "." + strconv.FormatInt(p.id, decimalBase)
}

func (p position) isSet() bool {
	return p.id > 0
}

func (p position) isNewerThan(other position) bool {
	return cmp.Or(cmp.Compare(p.millis, other.millis), cmp.Compare(p.id, other.id)) > 0
}
