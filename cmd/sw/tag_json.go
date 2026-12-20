package main

import (
	"silverwing-go/internal/application"
	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

// Desktop history and Git jobs share records. Shadow the persisted pipeline
// field only at the CLI boundary so it cannot leak stale status into Git output.
type gitOperation struct {
	domain.TagOperation
	GenbuStatus *struct{} `json:"genbuStatus,omitempty"`
}

type gitRecord struct {
	application.TagRecord
	GenbuStatus *struct{} `json:"genbuStatus,omitempty"`
}

func gitCommandData(data any) any {
	switch result := data.(type) {
	case []delivery.TagObservation:
		type status struct {
			delivery.TagObservation
			Operation gitOperation `json:"operation"`
		}
		var rows []status
		if result != nil {
			rows = make([]status, len(result))
		}
		for i, row := range result {
			rows[i] = status{row, gitOperation{TagOperation: row.Operation}}
		}
		return rows
	case application.CLITagJobResult:
		type item struct {
			application.CLITagJobItem
			Record *gitRecord `json:"record"`
		}
		var items []item
		if result.Items != nil {
			items = make([]item, len(result.Items))
		}
		for i, source := range result.Items {
			items[i].CLITagJobItem = source
			if source.Record != nil {
				items[i].Record = &gitRecord{TagRecord: *source.Record}
			}
		}
		return struct {
			application.CLITagJobResult
			Items []item `json:"items"`
		}{result, items}
	default:
		return data
	}
}
