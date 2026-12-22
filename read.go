package imagebank

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	defaultLimit    = 100
	maxLimit        = 500
	orderNewest     = "newest"
	orderOldest     = "oldest"
	sourceHandMade  = "hand-made"
	maxContentBytes = 11 << 20
	maxNear         = 12
	maxPromptQuery  = 1024
)

type verdictCounts struct {
	Unreviewed int `json:"unreviewed"`
	Keep       int `json:"keep"`
	Maybe      int `json:"maybe"`
	Reject     int `json:"reject"`
}

func (c *verdictCounts) add(status verdict) {
	switch status {
	case verdictUnreviewed:
		c.Unreviewed++
	case verdictKeep:
		c.Keep++
	case verdictMaybe:
		c.Maybe++
	case verdictReject:
		c.Reject++
	}
}

type collectionSummary struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Cover string `json:"cover"`
}

type projectSummary struct {
	Name        string              `json:"name"`
	Count       int                 `json:"count"`
	Collections []collectionSummary `json:"collections"`
}

type generatorSummary struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type overview struct {
	Version    string             `json:"version"`
	Total      int                `json:"total"`
	Counts     verdictCounts      `json:"counts"`
	Projects   []projectSummary   `json:"projects"`
	Generators []generatorSummary `json:"generators"`
}

type namedPlace struct {
	Name string `json:"name"`
}

type lotTally struct {
	count int
	cover string
}

func readOverview(ctx context.Context, source *bank, _ contracts.OperationCall) (contracts.OperationOutput, error) {
	var health struct {
		Version string `json:"version"`
	}
	if err := source.get(ctx, "/v1/health", nil, &health); err != nil {
		return contracts.OperationOutput{}, err
	}
	view := overview{Version: health.Version, Projects: []projectSummary{}, Generators: []generatorSummary{}}
	lots := make(map[string]lotTally)
	generators := make(map[string]int)
	err := source.walk(ctx, nil, func(item *entry) {
		view.Total++
		view.Counts.add(item.Annotation.Status)
		generators[item.generator()]++
		tally := lots[item.lot()]
		tally.count++
		tally.cover = cmp.Or(tally.cover, item.Image.Hash)
		lots[item.lot()] = tally
	})
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if view.Projects, err = source.projects(ctx, lots); err != nil {
		return contracts.OperationOutput{}, err
	}
	for name, count := range generators {
		view.Generators = append(view.Generators, generatorSummary{Name: name, Count: count})
	}
	slices.SortFunc(view.Generators, func(left, right generatorSummary) int {
		return cmp.Or(cmp.Compare(right.Count, left.Count), cmp.Compare(left.Name, right.Name))
	})
	return contracts.OperationOutput{Data: view}, nil
}

func (b *bank) projects(ctx context.Context, lots map[string]lotTally) ([]projectSummary, error) {
	var names []namedPlace
	if err := b.get(ctx, "/v1/projects", nil, &names); err != nil {
		return nil, err
	}
	projects := make([]projectSummary, 0, len(names))
	for _, named := range names {
		var collections []namedPlace
		if err := b.get(ctx, "/v1/projects/"+url.PathEscape(named.Name)+"/collections", nil, &collections); err != nil {
			return nil, err
		}
		project := projectSummary{Name: named.Name, Collections: make([]collectionSummary, 0, len(collections))}
		for _, collection := range collections {
			tally := lots[lot{project: named.Name, collection: collection.Name}.String()]
			project.Collections = append(project.Collections, collectionSummary{Name: collection.Name, Count: tally.count, Cover: tally.cover})
			project.Count += tally.count
		}
		projects = append(projects, project)
	}
	return projects, nil
}

type searchRequest struct {
	filters  url.Values
	find     string
	handMade bool
	oldest   bool
	limit    int
	after    position
}

func (r *searchRequest) needsWalk() bool {
	return r.find != "" || r.handMade || r.oldest
}

func (r *searchRequest) accepts(item *entry) bool {
	if r.handMade && item.generator() != "" {
		return false
	}
	return r.find == "" || mentions(item, r.find)
}

func (r *searchRequest) reaches(item *entry) bool {
	return !r.oldest || !r.after.isSet() || item.position().isNewerThan(r.after)
}

func caseFolded(text string) string {
	return strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(text, "İ", "i\u0307"), "ς", "σ"))
}

func mentions(item *entry, folded string) bool {
	if strings.HasPrefix(item.Image.Hash, folded) {
		return true
	}
	texts := append([]string{item.Name, item.Annotation.Note, item.prompt()}, item.Annotation.Tags...)
	if item.Generation != nil {
		texts = append(texts, item.Generation.Negative)
	}
	return slices.ContainsFunc(texts, func(text string) bool {
		return strings.Contains(caseFolded(text), folded)
	})
}

type searchAnswer struct {
	Entries []entry `json:"entries"`
	Total   *int    `json:"total"`
	Next    *string `json:"next"`
}

func searchOf(call contracts.OperationCall) (searchRequest, error) {
	request := searchRequest{filters: url.Values{}}
	for _, name := range []string{paramProject, paramCollection, paramGenerator, paramTag} {
		value, err := slugOf(call, name)
		if err != nil {
			return searchRequest{}, err
		}
		if value != "" {
			request.filters.Set(name, value)
		}
	}
	if request.filters.Has(paramCollection) && !request.filters.Has(paramProject) {
		return searchRequest{}, &ValueError{Param: paramCollection}
	}
	if raw, given := call.Value(paramStatus); given {
		status, err := parseVerdict(raw)
		if err != nil {
			return searchRequest{}, err
		}
		request.filters.Set(paramStatus, string(status))
	}
	find, _ := call.Value(paramFind)
	request.find = caseFolded(strings.TrimSpace(find))
	return request, errors.Join(request.takeChoices(call), request.takeNumbers(call), request.takeCursor(call))
}

func (r *searchRequest) takeChoices(call contracts.OperationCall) error {
	if source, given := call.Value(paramSource); given {
		if source != sourceHandMade || r.filters.Has(paramGenerator) {
			return &ValueError{Param: paramSource}
		}
		r.handMade = true
	}
	if order, given := call.Value(paramOrder); given {
		if order != orderNewest && order != orderOldest {
			return &ValueError{Param: paramOrder}
		}
		r.oldest = order == orderOldest
	}
	return nil
}

func (r *searchRequest) takeNumbers(call contracts.OperationCall) error {
	rating, err := numberOf(call, paramRating, 0, 0, maxRating)
	if err != nil {
		return err
	}
	if rating > 0 {
		r.filters.Set("min_rating", strconv.Itoa(rating))
	}
	r.limit, err = numberOf(call, paramLimit, defaultLimit, 1, maxLimit)
	return err
}

func (r *searchRequest) takeCursor(call contracts.OperationCall) error {
	raw, given := call.Value(paramAfter)
	if !given {
		return nil
	}
	after, err := parsePosition(raw)
	if err != nil {
		return err
	}
	r.after = after
	if !r.oldest {
		r.filters.Set(paramAfter, raw)
	}
	return nil
}

func search(ctx context.Context, source *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	request, err := searchOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	reader := source.searchPage
	if request.needsWalk() {
		reader = source.searchWalk
	}
	answer, err := reader(ctx, &request)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: answer}, nil
}

func (b *bank) searchPage(ctx context.Context, request *searchRequest) (searchAnswer, error) {
	page, err := b.page(ctx, request.filters, request.limit)
	if err != nil {
		return searchAnswer{}, err
	}
	if page.Total == nil && !request.after.isSet() {
		return searchAnswer{}, ErrResponseInvalid
	}
	answer := searchAnswer{Entries: page.Entries, Total: page.Total}
	if !page.isComplete() {
		answer.Next = &page.Next
	}
	return answer, nil
}

func (b *bank) searchWalk(ctx context.Context, request *searchRequest) (searchAnswer, error) {
	matches := []entry{}
	err := b.walk(ctx, request.filters, func(item *entry) {
		if request.accepts(item) && request.reaches(item) {
			matches = append(matches, *item)
		}
	})
	if err != nil {
		return searchAnswer{}, err
	}
	if request.oldest {
		slices.Reverse(matches)
	}
	answer := searchAnswer{Entries: matches[:min(request.limit, len(matches))]}
	if !request.after.isSet() {
		total := len(matches)
		answer.Total = &total
	}
	if len(answer.Entries) < len(matches) {
		next := answer.Entries[len(answer.Entries)-1].position().String()
		answer.Next = &next
	}
	return answer, nil
}

type entryDetail struct {
	Entry   entry        `json:"entry"`
	Journal []journalRow `json:"journal"`
	Near    []entry      `json:"near"`
}

func show(ctx context.Context, source *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	number, err := entryIDOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return source.detail(ctx, number)
}

func (b *bank) detail(ctx context.Context, number int64) (contracts.OperationOutput, error) {
	found, err := b.entry(ctx, number)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	journal, err := b.journal(ctx, number)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	near, err := b.samePrompt(ctx, &found)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: entryDetail{Entry: found, Journal: journal, Near: near}}, nil
}

func (b *bank) samePrompt(ctx context.Context, item *entry) ([]entry, error) {
	near := []entry{}
	prompt := item.prompt()
	if strings.TrimSpace(prompt) == "" {
		return near, nil
	}
	for entries, err := range b.pages(ctx, url.Values{paramProject: {item.Project}, "text": {openingOf(prompt)}}) {
		if err != nil {
			return nil, err
		}
		for index := range entries {
			other := &entries[index]
			if other.ID == item.ID || other.prompt() != prompt {
				continue
			}
			near = append(near, *other)
			if len(near) == maxNear {
				return near, nil
			}
		}
	}
	return near, nil
}

func openingOf(prompt string) string {
	if len(prompt) <= maxPromptQuery {
		return prompt
	}
	end := maxPromptQuery
	for !utf8.RuneStart(prompt[end]) {
		end--
	}
	return prompt[:end]
}

type imageContent struct {
	Format string `json:"format"`
	Data   string `json:"data"`
}

func content(ctx context.Context, source *bank, call contracts.OperationCall) (_ contracts.OperationOutput, err error) {
	hash, err := hashOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	file, err := source.image(ctx, hash)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	defer func() {
		err = errors.Join(err, file.Close())
	}()
	data, err := io.ReadAll(io.LimitReader(file, maxContentBytes+1))
	if err != nil {
		return contracts.OperationOutput{}, unreachable(ctx, err)
	}
	if len(data) > maxContentBytes {
		return contracts.OperationOutput{}, contracts.ErrConnectorTooLarge
	}
	format, isImage := strings.CutPrefix(file.contentType, "image/")
	if !isImage {
		return contracts.OperationOutput{}, ErrResponseInvalid
	}
	return contracts.OperationOutput{Data: imageContent{Format: format, Data: base64.StdEncoding.EncodeToString(data)}}, nil
}

func fetch(ctx context.Context, source *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
	hash, err := hashOf(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	file, err := source.image(ctx, hash)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Stream: file}, nil
}
