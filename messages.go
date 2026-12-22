package imagebank

import (
	"context"
	"errors"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	keyRefused       = "images.error.refused"
	keyValue         = "images.error.value"
	keyPartialTriage = "images.error.partial_triage"
	keyWrittenUnread = "images.error.written_unread"
)

type messageError struct {
	cause  error
	key    string
	params map[string]any
}

func (e *messageError) Error() string {
	return e.cause.Error()
}

func (e *messageError) Unwrap() error {
	return e.cause
}

func (e *messageError) MessageKey() string {
	return e.key
}

func (e *messageError) MessageParams() map[string]any {
	return e.params
}

type messageMapping struct {
	cause error
	key   string
}

func messageMappings() []messageMapping {
	return []messageMapping{
		{ErrBankUnreachable, "images.error.unreachable"},
		{ErrBankBusy, "images.error.busy"},
		{ErrResponseInvalid, "images.error.response_invalid"},
		{ErrResponseTooLarge, "images.error.response_too_large"},
		{ErrBankTooLarge, "images.error.bank_too_large"},
		{ErrNameTaken, "images.error.name_taken"},
		{ErrImageFormat, "images.error.image_format"},
		{ErrOutsideLot, "images.error.outside_lot"},
		{ErrNothingToChange, "images.error.nothing_to_change"},
		{ErrGeneratorMissing, "images.error.generator_missing"},
		{ErrSocketSetting, "images.error.socket_setting"},
		{ErrOwnerSetting, "images.error.owner_setting"},
		{ErrNoBankFolder, "images.error.no_bank_folder"},
	}
}

func withMessage(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrWrittenUnread) {
		return &messageError{cause: err, key: keyWrittenUnread}
	}
	if partial, isPartial := errors.AsType[*PartialTriageError](err); isPartial {
		return &messageError{cause: err, key: keyPartialTriage, params: map[string]any{"Written": partial.Written, "Asked": partial.Asked, "Cause": partial.Cause.Error()}}
	}
	if refused, isRefused := errors.AsType[*RefusalError](err); isRefused {
		return &messageError{cause: err, key: keyRefused, params: map[string]any{"Reason": refused.Reason}}
	}
	if value, isValue := errors.AsType[*ValueError](err); isValue {
		return &messageError{cause: err, key: keyValue, params: map[string]any{"Param": value.Param}}
	}
	for _, mapping := range messageMappings() {
		if errors.Is(err, mapping.cause) {
			return &messageError{cause: err, key: mapping.key}
		}
	}
	return err
}

type bankOperation func(context.Context, *bank, contracts.OperationCall) (contracts.OperationOutput, error)

func messaged(run bankOperation) bankOperation {
	return func(ctx context.Context, target *bank, call contracts.OperationCall) (contracts.OperationOutput, error) {
		output, err := run(ctx, target, call)
		return output, withMessage(err)
	}
}
