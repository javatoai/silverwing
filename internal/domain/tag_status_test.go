package domain

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestLegacyTagStatus(t *testing.T) {
	var op TagOperation
	if err := json.Unmarshal([]byte(`{"operationId":"id","folderName":"task","serviceName":"service","repositoryId":"repo","sourceBranch":"topic","remote":"origin","state":"SUCCESS","createdAt":"then","updatedAt":"now","genbuStatus":{"build":"FAILED","uat":"SUCCESS"}}`), &op); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(op)
	if err != nil || op.BuildStatus.Build != StageFailed || op.BuildStatus.Production != StageUnknown || bytes.Contains(raw, []byte("genbuStatus")) || !bytes.Contains(raw, []byte("buildStatus")) {
		t.Fatal(string(raw), err)
	}
}
