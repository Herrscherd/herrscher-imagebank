package imagebank

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	maxChanges      = 500
	shortHashLength = 12
	maxNameLength   = 200
)

var (
	// ErrOutsideLot reports a change to an image the lot does not hold.
	ErrOutsideLot = errors.New("the lot does not hold this image")
	// ErrNothingToChange reports a call that names no change.
	ErrNothingToChange = errors.New("the call names nothing to change")
	// ErrGeneratorMissing reports how an image was made without naming the generator that made it.
	ErrGeneratorMissing = errors.New("the generator is missing: a prompt, a model, a seed or a size needs one")
)

// PartialTriageError reports a triage that stopped after its first changes were written.
type PartialTriageError struct {
	Written int
	Asked   int
	Cause   error
}

func (e *PartialTriageError) Error() string {
	return fmt.Sprintf("the triage stopped after %d of %d images: %v", e.Written, e.Asked, e.Cause)
}

func (e *PartialTriageError) Unwrap() error {
	return e.Cause
}

func annotate(ctx context.Context, target *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	place, err := lotOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	number, err := entryIDOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	change, err := changeOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	found, err := target.entry(ctx, number)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if found.lot() != place.String() {
		return contracts.OperationOutput{}, ErrOutsideLot
	}
	if err := target.annotate(ctx, number, target.actor(ctx), &change); err != nil {
		return contracts.OperationOutput{}, err
	}
	return target.detail(ctx, number)
}

func changeOf(call contracts.OperationCall) (annotationChange, error) {
	var change annotationChange
	if raw, given := call.Value(paramStatus); given {
		status, err := parseVerdict(raw)
		if err != nil {
			return annotationChange{}, err
		}
		change.Status = status
	}
	if _, given := call.Value(paramRating); given {
		rating, err := numberOf(call, paramRating, 0, 0, maxRating)
		if err != nil {
			return annotationChange{}, err
		}
		change.Rating = &rating
	}
	if note, given := call.Value(paramNote); given {
		change.Note = &note
	}
	if tag, given := call.Value(paramTag); given {
		change.TagsAdd = []string{tag}
	}
	if tag, given := call.Value(paramUntag); given {
		change.TagsRemove = []string{tag}
	}
	if change.isEmpty() {
		return annotationChange{}, ErrNothingToChange
	}
	return change, nil
}

func store(ctx context.Context, target *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	place, err := lotOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	made, err := generationOf(call, contracts.PrincipalFrom(ctx))
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	file, given := call.Source(paramFile)
	if !given {
		return contracts.OperationOutput{}, contracts.ErrMissingParam
	}
	name, err := nameOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if name == "" {
		digest := sha256.Sum256(content)
		name = "image-" + hex.EncodeToString(digest[:])[:shortHashLength]
	}
	form := newEntry{Project: place.project, Collection: place.collection, Name: name}
	if made.Generator != "" {
		form.Generation = &made
	}
	stored, err := target.add(ctx, content, &form)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: stored}, nil
}

func nameOf(call contracts.OperationCall) (string, error) {
	name, _ := call.Value(paramName)
	if strings.TrimSpace(name) == "" {
		return "", nil
	}
	if name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > maxNameLength || strings.ContainsFunc(name, isUnnameable) {
		return "", &ValueError{Param: paramName}
	}
	return name, nil
}

func isUnnameable(letter rune) bool {
	return letter == '/' || unicode.In(letter, unicode.Cc, unicode.Cf)
}

func generationOf(call contracts.OperationCall, principal string) (generation, error) {
	var made generation
	described := false
	for name, field := range map[string]*string{
		paramGenerator: &made.Generator, paramModel: &made.Model, paramPrompt: &made.Prompt, paramNegative: &made.Negative,
	} {
		if value, given := call.Value(name); given && value != "" {
			*field = value
			described = true
		}
	}
	if raw, given := call.Value(paramSeed); given {
		seed, err := strconv.ParseInt(raw, decimalBase, wideBits)
		if err != nil {
			return generation{}, &ValueError{Param: paramSeed}
		}
		made.Seed, described = &seed, true
	}
	if raw, given := call.Value(paramSize); given {
		wide, err := strconv.ParseUint(raw, decimalBase, sizeBits)
		if err != nil || wide == 0 {
			return generation{}, &ValueError{Param: paramSize}
		}
		size := uint32(wide)
		made.Size, described = &size, true
	}
	if made.Generator == "" {
		if described {
			return generation{}, ErrGeneratorMissing
		}
		return made, nil
	}
	err := made.keepSession(principal)
	return made, err
}

func (g *generation) keepSession(principal string) error {
	session, isSession := strings.CutPrefix(principal, sessionPrefix)
	if !isSession {
		return nil
	}
	options, err := optionsOfSession(session)
	g.Options = options
	return err
}

type proposedChange struct {
	ID     int64    `json:"id"`
	Status verdict  `json:"status"`
	Reason string   `json:"reason"`
	Tags   []string `json:"tags"`
}

type triageAnswer struct {
	Lot     string        `json:"lot"`
	Changed int           `json:"changed"`
	Counts  verdictCounts `json:"counts"`
}

func triage(ctx context.Context, target *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	place, err := lotOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	changes, err := proposedChanges(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	actor, err := target.triageActor(ctx, call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	notes, err := target.notesOf(ctx, place)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	for index := range changes {
		if _, held := notes[changes[index].ID]; !held {
			return contracts.OperationOutput{}, ErrOutsideLot
		}
	}
	answer := triageAnswer{Lot: place.String()}
	for index := range changes {
		proposed := &changes[index]
		if err := target.annotate(ctx, proposed.ID, actor, proposed.over(notes[proposed.ID])); err != nil {
			if answer.Changed == 0 {
				return contracts.OperationOutput{}, err
			}
			return contracts.OperationOutput{}, &PartialTriageError{Written: answer.Changed, Asked: len(changes), Cause: err}
		}
		answer.Changed++
		answer.Counts.add(proposed.Status)
	}
	return contracts.OperationOutput{Data: answer}, nil
}

func (c *proposedChange) over(note string) *annotationChange {
	change := &annotationChange{Status: c.Status, TagsAdd: c.Tags}
	if reason := strings.TrimSpace(c.Reason); note == "" && reason != "" {
		change.Note = &reason
	}
	return change
}

func (b *bank) triageActor(ctx context.Context, call contracts.OperationCall) (string, error) {
	author, given := call.Value(paramAuthor)
	if !given || !speaksForTheOwner(contracts.PrincipalFrom(ctx)) {
		return b.actor(ctx), nil
	}
	if author == "" {
		return "", &ValueError{Param: paramAuthor}
	}
	return actorOf(sessionPrefix+author, b.owner), nil
}

func (b *bank) notesOf(ctx context.Context, place lot) (map[int64]string, error) {
	notes := make(map[int64]string)
	err := b.walk(ctx, url.Values{paramProject: {place.project}, paramCollection: {place.collection}}, func(item *entry) {
		notes[item.ID] = item.Annotation.Note
	})
	return notes, err
}

func proposedChanges(call contracts.OperationCall) ([]proposedChange, error) {
	raw, _ := call.Value(paramChanges)
	var changes []proposedChange
	if err := json.Unmarshal([]byte(raw), &changes); err != nil {
		return nil, &ValueError{Param: paramChanges}
	}
	if len(changes) == 0 {
		return nil, ErrNothingToChange
	}
	if len(changes) > maxChanges {
		return nil, &ValueError{Param: paramChanges}
	}
	seen := make(map[int64]bool, len(changes))
	for index := range changes {
		change := &changes[index]
		if change.ID <= 0 || seen[change.ID] || !change.decides() {
			return nil, &ValueError{Param: paramChanges}
		}
		seen[change.ID] = true
	}
	return changes, nil
}

func (c *proposedChange) decides() bool {
	return c.Status == verdictKeep || c.Status == verdictMaybe || c.Status == verdictReject
}
