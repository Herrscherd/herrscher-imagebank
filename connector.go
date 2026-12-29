// Package imagebank is the image bank connector of herrscher: it reads and writes an imagebank through the HTTP API of its owner-only socket.
package imagebank

import (
	"context"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-contracts/ui"
)

const (
	operationOverview = string(ui.GalleryOverviewRead)
	operationSearch   = string(ui.GallerySearchRead)
	operationShow     = string(ui.GalleryShowRead)
	operationContent  = string(ui.GalleryContentRead)
	operationFetch    = "fetch"
	operationAnnotate = string(ui.GalleryAnnotateWrite)
	operationStore    = string(ui.GalleryStoreWrite)
	operationTriage   = string(ui.GalleryTriageWrite)

	kindImagebank = "imagebank"

	maxSearchBytes = connector.MaxOperationDataBytes
	maxShowBytes   = 4 << 20
)

// Connector declares the image bank connector.
func Connector() *connector.Connector {
	return connector.New(Family, kinds(), openBank, append(readOperations(), writeOperations()...)...)
}

func openBank(_ context.Context, config connector.Config, _ connector.Secrets) (*bank, error) {
	return connectionOf(config)
}

func kinds() []connector.Kind {
	return []connector.Kind{{
		Name: kindImagebank, Help: "images.kind", SignIn: connector.SignInNone,
		Settings: []connector.Setting{
			{Key: settingSocket, Help: "images.setting.socket"},
			{Key: settingOwner, Help: "images.setting.owner"},
		},
	}}
}

func readOperations() []connector.Operation[*bank] {
	return []connector.Operation[*bank]{
		connector.NewOperation(connector.OperationSpec{
			Name: operationOverview, Help: "images.op.overview", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{bankParam()},
		}, messaged(readOverview)).WithText(overviewText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationSearch, Help: "images.op.search", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: append([]connector.OperationParam{bankParam()}, optionalValues(
				paramProject, paramCollection, paramStatus, paramRating, paramGenerator, paramSource,
				paramTag, paramFind, paramOrder, paramLimit, paramAfter,
			)...),
			MaxDataBytes: maxSearchBytes,
		}, messaged(search)).WithText(searchText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationShow, Help: "images.op.show", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params:       []connector.OperationParam{bankParam(), requiredValue(paramEntry)},
			MaxDataBytes: maxShowBytes,
		}, messaged(show)).WithText(detailText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationContent, Help: "images.op.content", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params:       []connector.OperationParam{bankParam(), requiredValue(paramHash)},
			MaxDataBytes: connector.MaxOperationDataBytes,
		}, messaged(content)),
		connector.NewOperation(connector.OperationSpec{
			Name: operationFetch, Help: "images.op.fetch", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{
				bankParam(), requiredValue(paramHash),
				{Name: paramTo, Help: helpOf(paramTo), Role: connector.ParamLocalSink, Required: true},
			},
			Stream: true, MaxBytes: maxImageBytes,
		}, messaged(fetch)),
	}
}

func writeOperations() []connector.Operation[*bank] {
	return []connector.Operation[*bank]{
		connector.NewOperation(connector.OperationSpec{
			Name: operationAnnotate, Help: "images.op.annotate", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite,
			Params: append([]connector.OperationParam{bankParam(), lotParam(), requiredValue(paramEntry)},
				optionalValues(paramStatus, paramRating, paramTag, paramUntag, paramNote)...),
			MaxDataBytes: maxShowBytes,
		}, messaged(annotate)).WithText(detailText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationStore, Help: "images.op.store", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite,
			Params: append([]connector.OperationParam{
				bankParam(), lotParam(),
				{Name: paramFile, Help: helpOf(paramFile), Role: connector.ParamLocalSource, Required: true},
			}, optionalValues(paramName, paramGenerator, paramModel, paramPrompt, paramNegative, paramSeed, paramSize)...),
			MaxBytes: maxImageBytes,
		}, messaged(store)).WithText(storeText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationTriage, Help: "images.op.triage", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: append([]connector.OperationParam{bankParam(), lotParam(), requiredValue(paramChanges), authorParam()},
				optionalValues(paramSummary, paramSteps)...),
		}, messaged(triage)).WithText(triageText),
	}
}

func helpOf(param string) string {
	return "images.param." + param
}

func bankParam() connector.OperationParam {
	return connector.OperationParam{Name: paramBank, Help: helpOf(paramBank), Role: connector.ParamTarget, Required: true}
}

func lotParam() connector.OperationParam {
	return connector.OperationParam{Name: paramLot, Help: helpOf(paramLot), Role: connector.ParamScopedPath, Required: true}
}

func authorParam() connector.OperationParam {
	return connector.OperationParam{Name: paramAuthor, Help: helpOf(paramAuthor), Role: connector.ParamValue, OperatorOnly: true}
}

func requiredValue(name string) connector.OperationParam {
	return connector.OperationParam{Name: name, Help: helpOf(name), Role: connector.ParamValue, Required: true}
}

func optionalValues(names ...string) []connector.OperationParam {
	params := make([]connector.OperationParam, 0, len(names))
	for _, name := range names {
		params = append(params, connector.OperationParam{Name: name, Help: helpOf(name), Role: connector.ParamValue})
	}
	return params
}
