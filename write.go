package imagebank

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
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
	ErrGeneratorMissing = errors.New("the generator is missing: a prompt, a negative prompt, a model, a seed or a size needs one")
	// ErrWrittenUnread reports a change that was written to an image the bank then failed to give back.
	ErrWrittenUnread = errors.New("the change was written, the image could not be read again")
)

// PartialTriageError reports a triage that stopped after the bank confirmed its first changes, the one in flight being unknown when its answer was lost.
type PartialTriageError struct {
	Written int
	Asked   int
	Cause   error
}

func (e *PartialTriageError) Error() string {
	return fmt.Sprintf("the triage stopped, %d of %d images confirmed written: %v", e.Written, e.Asked, e.Cause)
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
	return target.detailAfterWrite(ctx, number)
}

func (b *bank) detailAfterWrite(ctx context.Context, number int64) (contracts.OperationOutput, error) {
	shown, err := b.detail(ctx, number)
	if err != nil {
		return contracts.OperationOutput{}, fmt.Errorf("%w: %w", ErrWrittenUnread, afterWrite(err))
	}
	return shown, nil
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
	note, noteErr := textOf(call, paramNote)
	if _, given := call.Value(paramNote); given {
		change.Note = &note
	}
	added, addedErr := tagsOf(call, paramTag)
	removed, removedErr := tagsOf(call, paramUntag)
	if err := cmp.Or(noteErr, addedErr, removedErr); err != nil {
		return annotationChange{}, err
	}
	change.TagsAdd, change.TagsRemove = added, removed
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
	return letter == '/' || unicode.In(letter, unicode.Cc, unicode.Cf) && !unicode.Is(unicode.Join_Control, letter)
}

func generationOf(call contracts.OperationCall, principal string) (generation, error) {
	generator, generatorErr := slugOf(call, paramGenerator)
	prompt, promptErr := textOf(call, paramPrompt)
	negative, negativeErr := textOf(call, paramNegative)
	if err := cmp.Or(generatorErr, promptErr, negativeErr); err != nil {
		return generation{}, err
	}
	model, _ := call.Value(paramModel)
	made := generation{Generator: generator, Model: model, Prompt: prompt, Negative: negative}
	described := made.Model != "" || made.Prompt != "" || made.Negative != ""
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
	held, err := target.annotationsOf(ctx, place)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	for index := range changes {
		judged, isHeld := held[changes[index].ID]
		if !isHeld {
			return contracts.OperationOutput{}, ErrOutsideLot
		}
		if judged.tagsWith(changes[index].Tags) > maxTagsPerImage {
			return contracts.OperationOutput{}, &ValueError{Param: paramChanges}
		}
	}
	answer := triageAnswer{Lot: place.String()}
	for index := range changes {
		proposed := &changes[index]
		if err := target.judge(ctx, actor, proposed, held[proposed.ID].Note); err != nil {
			if answer.Changed == 0 {
				return contracts.OperationOutput{}, err
			}
			return contracts.OperationOutput{}, &PartialTriageError{Written: answer.Changed, Asked: len(changes), Cause: afterWrite(err)}
		}
		answer.Changed++
		answer.Counts.add(proposed.Status)
	}
	return contracts.OperationOutput{Data: answer}, nil
}

func (b *bank) judge(ctx context.Context, actor string, proposed *proposedChange, note string) error {
	change := annotationChange{Status: proposed.Status, TagsAdd: proposed.Tags}
	if reason := proposed.note(); note == "" && reason != "" {
		current, err := b.entry(ctx, proposed.ID)
		if err != nil {
			return err
		}
		if current.Annotation.Note == "" {
			change.Note = &reason
		}
	}
	return b.annotate(ctx, proposed.ID, actor, &change)
}

func (c *proposedChange) note() string {
	return strings.TrimSpace(c.Reason)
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

func (b *bank) annotationsOf(ctx context.Context, place lot) (map[int64]annotation, error) {
	held := make(map[int64]annotation)
	err := b.walk(ctx, url.Values{paramProject: {place.project}, paramCollection: {place.collection}}, func(item *entry) {
		held[item.ID] = item.Annotation
	})
	return held, err
}

func proposedChanges(call contracts.OperationCall) ([]proposedChange, error) {
	raw, _ := call.Value(paramChanges)
	changes, err := decodedChanges(raw)
	if err != nil {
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
		if change.ID <= 0 || seen[change.ID] || !change.isWritable() {
			return nil, &ValueError{Param: paramChanges}
		}
		seen[change.ID] = true
	}
	return changes, nil
}

func decodedChanges(raw string) ([]proposedChange, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var changes []proposedChange
	if err := decoder.Decode(&changes); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, &ValueError{Param: paramChanges}
	}
	return changes, nil
}

func (c *proposedChange) isWritable() bool {
	return c.decides() && len(c.note()) <= maxTextBytes && len(c.Tags) <= maxTagsPerChange &&
		!slices.ContainsFunc(c.Tags, func(tag string) bool { return !isSlug(tag) })
}

func (c *proposedChange) decides() bool {
	return c.Status == verdictKeep || c.Status == verdictMaybe || c.Status == verdictReject
}
