// Package imagebank is the image bank connector of herrscher: it reads and writes an imagebank through the HTTP API of its owner-only socket.
package imagebank

import (
	"context"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	operationOverview = string(contracts.GalleryOverviewRead)
	operationSearch   = string(contracts.GallerySearchRead)
	operationShow     = string(contracts.GalleryShowRead)
	operationContent  = string(contracts.GalleryContentRead)
	operationFetch    = "fetch"
	operationAnnotate = string(contracts.GalleryAnnotateWrite)
	operationStore    = string(contracts.GalleryStoreWrite)
	operationTriage   = string(contracts.GalleryTriageWrite)

	kindImagebank = "imagebank"

	maxSearchBytes = contracts.MaxOperationDataBytes
	maxShowBytes   = 4 << 20
)

// Connector declares the image bank connector.
func Connector() *contracts.Connector {
	return contracts.NewConnector(Family, kinds(), openBank, append(readOperations(), writeOperations()...)...)
}

func openBank(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets) (*bank, error) {
	return connectionOf(config)
}

func kinds() []contracts.ConnectorKind {
	return []contracts.ConnectorKind{{
		Name: kindImagebank, Help: "images.kind", SignIn: contracts.SignInNone,
		Settings: []contracts.ConnectorSetting{
			{Key: settingSocket, Help: "images.setting.socket"},
			{Key: settingOwner, Help: "images.setting.owner"},
		},
	}}
}

func readOperations() []contracts.Operation[*bank] {
	return []contracts.Operation[*bank]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationOverview, Help: "images.op.overview", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{bankParam()},
		}, messaged(readOverview)).WithText(overviewText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationSearch, Help: "images.op.search", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: append([]contracts.OperationParam{bankParam()}, optionalValues(
				paramProject, paramCollection, paramStatus, paramRating, paramGenerator, paramSource,
				paramTag, paramFind, paramOrder, paramLimit, paramAfter,
			)...),
			MaxDataBytes: maxSearchBytes,
		}, messaged(search)).WithText(searchText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationShow, Help: "images.op.show", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params:       []contracts.OperationParam{bankParam(), requiredValue(paramEntry)},
			MaxDataBytes: maxShowBytes,
		}, messaged(show)).WithText(detailText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationContent, Help: "images.op.content", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params:       []contracts.OperationParam{bankParam(), requiredValue(paramHash)},
			MaxDataBytes: contracts.MaxOperationDataBytes,
		}, messaged(content)),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationFetch, Help: "images.op.fetch", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{
				bankParam(), requiredValue(paramHash),
				{Name: paramTo, Help: helpOf(paramTo), Role: contracts.ParamLocalSink, Required: true},
			},
			Stream: true, MaxBytes: maxImageBytes,
		}, messaged(fetch)),
	}
}

func writeOperations() []contracts.Operation[*bank] {
	return []contracts.Operation[*bank]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationAnnotate, Help: "images.op.annotate", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite,
			Params: append([]contracts.OperationParam{bankParam(), lotParam(), requiredValue(paramEntry)},
				optionalValues(paramStatus, paramRating, paramTag, paramUntag, paramNote)...),
			MaxDataBytes: maxShowBytes,
		}, messaged(annotate)).WithText(detailText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationStore, Help: "images.op.store", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite,
			Params: append([]contracts.OperationParam{
				bankParam(), lotParam(),
				{Name: paramFile, Help: helpOf(paramFile), Role: contracts.ParamLocalSource, Required: true},
			}, optionalValues(paramName, paramGenerator, paramModel, paramPrompt, paramNegative, paramSeed, paramSize)...),
			MaxBytes: maxImageBytes,
		}, messaged(store)).WithText(storeText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationTriage, Help: "images.op.triage", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: append([]contracts.OperationParam{bankParam(), lotParam(), requiredValue(paramChanges), authorParam()},
				optionalValues(paramSummary, paramSteps)...),
		}, messaged(triage)).WithText(triageText),
	}
}

func helpOf(param string) string {
	return "images.param." + param
}

func bankParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramBank, Help: helpOf(paramBank), Role: contracts.ParamTarget, Required: true}
}

func lotParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramLot, Help: helpOf(paramLot), Role: contracts.ParamScopedPath, Required: true}
}

func authorParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramAuthor, Help: helpOf(paramAuthor), Role: contracts.ParamValue, OperatorOnly: true}
}

func requiredValue(name string) contracts.OperationParam {
	return contracts.OperationParam{Name: name, Help: helpOf(name), Role: contracts.ParamValue, Required: true}
}

func optionalValues(names ...string) []contracts.OperationParam {
	params := make([]contracts.OperationParam, 0, len(names))
	for _, name := range names {
		params = append(params, contracts.OperationParam{Name: name, Help: helpOf(name), Role: contracts.ParamValue})
	}
	return params
}
