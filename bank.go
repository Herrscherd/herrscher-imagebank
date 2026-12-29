package imagebank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const (
	bankBase         = "http://localhost"
	clientName       = "herrscher"
	headerClient     = "X-Imagebank-Client"
	headerActor      = "X-Imagebank-Actor"
	requestTimeout   = 60 * time.Second
	maxResponseBytes = 64 << 20
	maxRefusalBytes  = 64 << 10
	maxImageBytes    = 32 << 20
	walkPageSize     = 500
	maxWalkImages    = 50_000
)

var (
	// ErrBankUnreachable reports that no bank listens on the socket of the instance.
	ErrBankUnreachable = errors.New("the image bank could not be reached")
	// ErrBankBusy reports that the bank serves too many calls at once.
	ErrBankBusy = errors.New("the image bank is busy")
	// ErrResponseInvalid reports an answer that is not the JSON the bank documents.
	ErrResponseInvalid = errors.New("the image bank answered something unreadable")
	// ErrResponseTooLarge reports an answer above the size a call accepts.
	ErrResponseTooLarge = errors.New("the image bank answered more than the call accepts")
	// ErrBankTooLarge reports a selection of more entries than one call reads.
	ErrBankTooLarge = errors.New("the selection holds more images than one call reads")
	// ErrNameTaken reports that the collection already holds an entry of that name.
	ErrNameTaken = errors.New("the collection already holds an image of that name")
	// ErrImageFormat reports a file the bank does not take as an image.
	ErrImageFormat = errors.New("the bank does not take this file as an image")
)

// RefusalError is a refusal of the bank that no other error of this package names.
type RefusalError struct {
	Status int
	Reason string
}

func (e *RefusalError) Error() string {
	return fmt.Sprintf("the image bank refused the call (status %d): %s", e.Status, e.Reason)
}

type bank struct {
	client *http.Client
	owner  string
}

func newBank(socket, owner string) *bank {
	dialer := &net.Dialer{}
	return &bank{
		owner: owner,
		client: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: refuseRedirect,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer.DialContext(ctx, "unix", socket)
				},
			},
		},
	}
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (b *bank) Close() error {
	b.client.CloseIdleConnections()
	return nil
}

func (b *bank) actor(ctx context.Context) string {
	return actorOf(contracts.PrincipalFrom(ctx), b.owner)
}

func (b *bank) get(ctx context.Context, endpoint string, query url.Values, out any) error {
	target := endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, bankBase+target, http.NoBody)
	if err != nil {
		return err
	}
	return b.exchange(request, out)
}

func (b *bank) write(ctx context.Context, method, endpoint, actor, contentType string, body []byte, out any) error {
	request, err := http.NewRequestWithContext(ctx, method, bankBase+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set(headerClient, clientName)
	request.Header.Set(headerActor, actor)
	return b.exchange(request, out)
}

func (b *bank) exchange(request *http.Request, out any) (err error) {
	response, err := b.send(request)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, response.Body.Close())
	}()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return unreachable(request.Context(), err)
	}
	if len(body) > maxResponseBytes {
		return ErrResponseTooLarge
	}
	if err := json.Unmarshal(body, out); err != nil {
		return ErrResponseInvalid
	}
	return nil
}

func (b *bank) send(request *http.Request) (*http.Response, error) {
	response, err := b.client.Do(request)
	if err != nil {
		return nil, unreachable(request.Context(), err)
	}
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		return response, nil
	}
	return nil, errors.Join(refusalOf(response), response.Body.Close())
}

func unreachable(ctx context.Context, cause error) error {
	if cancelled := ctx.Err(); cancelled != nil {
		return cancelled
	}
	if dialFailure, isNetwork := errors.AsType[*net.OpError](cause); isNetwork && dialFailure.Op == "dial" {
		return fmt.Errorf("%w: %w", ErrBankUnreachable, connector.ErrUnsent)
	}
	return ErrBankUnreachable
}

func afterWrite(cause error) error {
	if errors.Is(cause, connector.ErrUnsent) {
		return ErrBankUnreachable
	}
	return cause
}

type refusalBody struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

func refusalOf(response *http.Response) error {
	switch response.StatusCode {
	case http.StatusNotFound:
		return connector.ErrNotFound
	case http.StatusConflict:
		return ErrNameTaken
	case http.StatusRequestEntityTooLarge:
		return connector.ErrTooLarge
	case http.StatusUnsupportedMediaType:
		return ErrImageFormat
	case http.StatusServiceUnavailable:
		return ErrBankBusy
	}
	var refused refusalBody
	if err := json.NewDecoder(io.LimitReader(response.Body, maxRefusalBytes)).Decode(&refused); err != nil || refused.Error.Message == "" {
		return &RefusalError{Status: response.StatusCode, Reason: http.StatusText(response.StatusCode)}
	}
	return &RefusalError{Status: response.StatusCode, Reason: refused.Error.Message}
}

func (b *bank) page(ctx context.Context, filters url.Values, limit int) (entryPage, error) {
	query := make(url.Values, len(filters)+1)
	maps.Copy(query, filters)
	for {
		query.Set(paramLimit, strconv.Itoa(limit))
		page := entryPage{limit: limit}
		err := b.get(ctx, "/v1/entries", query, &page)
		if errors.Is(err, ErrResponseTooLarge) && limit > 1 {
			limit /= 2
			continue
		}
		if err == nil && page.isInvalid() {
			err = ErrResponseInvalid
		}
		return page, err
	}
}

func (b *bank) pages(ctx context.Context, filters url.Values) iter.Seq2[[]entry, error] {
	return func(yield func([]entry, error) bool) {
		query := make(url.Values, len(filters))
		maps.Copy(query, filters)
		limit, read := walkPageSize, 0
		for {
			page, err := b.page(ctx, query, limit)
			if read += len(page.Entries); read > maxWalkImages {
				yield(nil, ErrBankTooLarge)
				return
			}
			if !yield(page.Entries, err) || err != nil || page.Next == "" {
				return
			}
			query.Set(paramAfter, page.Next)
			limit = page.limit
		}
	}
}

func (b *bank) walk(ctx context.Context, filters url.Values, visit func(*entry)) error {
	for entries, err := range b.pages(ctx, filters) {
		if err != nil {
			return err
		}
		for index := range entries {
			visit(&entries[index])
		}
	}
	return nil
}

func entryPath(number int64) string {
	return "/v1/entries/" + strconv.FormatInt(number, decimalBase)
}

func (b *bank) entry(ctx context.Context, number int64) (entry, error) {
	var found entry
	err := b.get(ctx, entryPath(number), nil, &found)
	return found, err
}

func (b *bank) journal(ctx context.Context, number int64) ([]journalRow, error) {
	var rows []journalRow
	err := b.get(ctx, entryPath(number)+"/history", nil, &rows)
	return rows, err
}

func (b *bank) annotate(ctx context.Context, number int64, actor string, change *annotationChange) error {
	body, err := json.Marshal(change)
	if err != nil {
		return err
	}
	var written annotation
	return b.write(ctx, http.MethodPatch, entryPath(number)+"/annotation", actor, "application/json", body, &written)
}

type imageFile struct {
	io.ReadCloser

	contentType string
}

func (b *bank) image(ctx context.Context, hash string) (imageFile, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, bankBase+"/v1/images/"+url.PathEscape(hash), http.NoBody)
	if err != nil {
		return imageFile{}, err
	}
	response, err := b.send(request)
	if err != nil {
		return imageFile{}, err
	}
	return imageFile{ReadCloser: response.Body, contentType: response.Header.Get("Content-Type")}, nil
}

type newEntry struct {
	Project    string      `json:"project"`
	Collection string      `json:"collection"`
	Name       string      `json:"name"`
	Generation *generation `json:"generation,omitempty"`
}

func (b *bank) add(ctx context.Context, content []byte, form *newEntry) (entry, error) {
	sent, err := multipartOf(content, form)
	if err != nil {
		return entry{}, err
	}
	var stored entry
	err = b.write(ctx, http.MethodPost, "/v1/entries", b.actor(ctx), sent.contentType, sent.body, &stored)
	return stored, err
}

type upload struct {
	contentType string
	body        []byte
}

func multipartOf(content []byte, form *newEntry) (upload, error) {
	described, err := json.Marshal(form)
	if err != nil {
		return upload{}, err
	}
	var buffer bytes.Buffer
	parts := multipart.NewWriter(&buffer)
	fieldErr := parts.WriteField("entry", string(described))
	file, err := parts.CreateFormFile("image", form.Name)
	if err != nil {
		return upload{}, err
	}
	_, writeErr := file.Write(content)
	closeErr := parts.Close()
	return upload{contentType: parts.FormDataContentType(), body: buffer.Bytes()}, errors.Join(fieldErr, writeErr, closeErr)
}
