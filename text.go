package imagebank

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const columnGap = "  "

func overviewText(view connector.TextView) (string, error) {
	var read ui.GalleryOverview
	if err := json.Unmarshal(view.Data, &read); err != nil {
		return "", err
	}
	lines := []string{view.Text("images.overview.counts", map[string]any{
		"Total": read.Total, "Unreviewed": read.Counts.Unreviewed, "Keep": read.Counts.Keep, "Maybe": read.Counts.Maybe, "Reject": read.Counts.Reject,
	})}
	for index := range read.Projects {
		project := &read.Projects[index]
		for _, collection := range project.Collections {
			place := lot{project: project.Name, collection: collection.Name}
			lines = append(lines, place.String()+columnGap+strconv.Itoa(collection.Count))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func entryLine(item *entry) string {
	columns := []string{
		"#" + strconv.FormatInt(item.ID, decimalBase), item.lot(), item.Name,
		strconv.Itoa(item.Image.Width) + "x" + strconv.Itoa(item.Image.Height), string(item.Annotation.Status),
	}
	if item.Annotation.Rating > 0 {
		columns = append(columns, strconv.Itoa(item.Annotation.Rating)+"/"+strconv.Itoa(maxRating))
	}
	if len(item.Annotation.Tags) > 0 {
		columns = append(columns, strings.Join(item.Annotation.Tags, ","))
	}
	return strings.Join(append(columns, item.Image.Hash), columnGap)
}

func searchText(view connector.TextView) (string, error) {
	var answer searchAnswer
	if err := json.Unmarshal(view.Data, &answer); err != nil {
		return "", err
	}
	if len(answer.Entries) == 0 {
		return view.Text("images.search.empty", nil), nil
	}
	lines := make([]string, 0, len(answer.Entries)+1)
	for index := range answer.Entries {
		lines = append(lines, entryLine(&answer.Entries[index]))
	}
	if answer.Next != nil {
		lines = append(lines, nextPageLine(view, &answer))
	}
	return strings.Join(lines, "\n"), nil
}

func nextPageLine(view connector.TextView, answer *searchAnswer) string {
	if answer.Total == nil {
		return view.Text("images.search.next", map[string]any{"Next": *answer.Next})
	}
	return view.Text("images.search.more", map[string]any{"Total": *answer.Total, "Next": *answer.Next})
}

func detailText(view connector.TextView) (string, error) {
	var detail entryDetail
	if err := json.Unmarshal(view.Data, &detail); err != nil {
		return "", err
	}
	lines := []string{entryLine(&detail.Entry)}
	if prompt := detail.Entry.prompt(); prompt != "" {
		lines = append(lines, prompt)
	}
	if detail.Entry.Annotation.Note != "" {
		lines = append(lines, detail.Entry.Annotation.Note)
	}
	for _, row := range detail.Journal {
		columns := []string{row.At, row.Actor, row.Field, row.Before + " -> " + row.After}
		if row.Via != "" {
			columns = append(columns, row.Via)
		}
		lines = append(lines, strings.Join(columns, columnGap))
	}
	return strings.Join(lines, "\n"), nil
}

func storeText(view connector.TextView) (string, error) {
	var stored entry
	if err := json.Unmarshal(view.Data, &stored); err != nil {
		return "", err
	}
	return view.Text("images.store.stored", map[string]any{"ID": stored.ID, "Name": stored.Name, "Lot": stored.lot()}), nil
}

func triageText(view connector.TextView) (string, error) {
	var answer triageAnswer
	if err := json.Unmarshal(view.Data, &answer); err != nil {
		return "", err
	}
	return view.Text("images.triage.applied", map[string]any{
		"Lot": answer.Lot, "Changed": answer.Changed, "Keep": answer.Counts.Keep, "Maybe": answer.Counts.Maybe, "Reject": answer.Counts.Reject,
	}), nil
}
