package imagebank

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

type image struct {
	Hash   string `json:"hash"`
	Format string `json:"format"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  int64  `json:"bytes"`
}

const (
	optionClient  = "client"
	optionName    = "name"
	optionSession = "session"
)

type generationOptions map[string]json.RawMessage

func (o *generationOptions) UnmarshalJSON(raw []byte) error {
	var held map[string]json.RawMessage
	if err := json.Unmarshal(raw, &held); err != nil {
		return err
	}
	session, named := held[optionName]
	if named && string(held[optionClient]) == strconv.Quote(clientName) {
		held[optionSession] = session
	}
	*o = held
	return nil
}

func optionsOfSession(session string) (generationOptions, error) {
	name, err := json.Marshal(session)
	return generationOptions{optionClient: json.RawMessage(strconv.Quote(clientName)), optionName: name}, err
}

type generation struct {
	Generator string            `json:"generator"`
	Model     string            `json:"model,omitempty"`
	Prompt    string            `json:"prompt,omitempty"`
	Negative  string            `json:"negative,omitempty"`
	Seed      *int64            `json:"seed,omitempty"`
	Size      *uint32           `json:"size,omitempty"`
	Options   generationOptions `json:"options,omitempty"`
}

type annotation struct {
	Status    contracts.GalleryVerdict `json:"status"`
	Rating    int                      `json:"rating"`
	Note      string                   `json:"note"`
	Tags      []string                 `json:"tags"`
	UpdatedAt string                   `json:"updated_at"`
}

func (a *annotation) tagsWith(added []string) int {
	tags := slices.Concat(a.Tags, added)
	slices.Sort(tags)
	return len(slices.Compact(tags))
}

type entry struct {
	ID         int64       `json:"id"`
	Project    string      `json:"project"`
	Collection string      `json:"collection"`
	Name       string      `json:"name"`
	Origin     string      `json:"origin"`
	SourcePath string      `json:"source_path,omitempty"`
	CreatedAt  time.Time   `json:"created_at"`
	Image      image       `json:"image"`
	Generation *generation `json:"generation,omitempty"`
	Annotation annotation  `json:"annotation"`
}

func (e *entry) lot() string {
	return e.Project + "/" + e.Collection
}

func (e *entry) generator() string {
	if e.Generation == nil {
		return ""
	}
	return e.Generation.Generator
}

func (e *entry) prompt() string {
	if e.Generation == nil {
		return ""
	}
	return e.Generation.Prompt
}

type journalRow struct {
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Via    string `json:"via,omitempty"`
}

type entryPage struct {
	Entries []entry `json:"entries"`
	Total   *int    `json:"total"`
	Next    string  `json:"next"`

	limit int
}

func (p *entryPage) isInvalid() bool {
	return p.Entries == nil || p.Next != "" && len(p.Entries) == 0
}

func (p *entryPage) isComplete() bool {
	return p.Next == "" || p.Total != nil && *p.Total <= len(p.Entries)
}

type annotationChange struct {
	Status      contracts.GalleryVerdict `json:"status,omitempty"`
	Rating      *int                     `json:"rating,omitempty"`
	Note        *string                  `json:"note,omitempty"`
	NoteIfEmpty string                   `json:"note_if_empty,omitempty"`
	TagsAdd     []string                 `json:"tags_add,omitempty"`
	TagsRemove  []string                 `json:"tags_remove,omitempty"`
}

func (c *annotationChange) isEmpty() bool {
	return c.Status == "" && c.Rating == nil && c.Note == nil && len(c.TagsAdd) == 0 && len(c.TagsRemove) == 0
}
