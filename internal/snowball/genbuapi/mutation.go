package genbuapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// mutationNotSent marks a failure before dispatch to Genbu.
type mutationNotSent struct{ cause error }

func (err *mutationNotSent) Error() string { return err.cause.Error() }
func (err *mutationNotSent) Unwrap() error { return err.cause }
func (*mutationNotSent) RequestNotSent()   {}

func (client *genbuClient) writeMutation(method, path string, body []byte, appID, token string, rejected, unknown error) error {
	if err := client.ctx.Err(); err != nil {
		return &mutationNotSent{cause: err}
	}
	request, err := http.NewRequestWithContext(client.ctx, method, client.genbuURL+path, bytes.NewReader(body))
	if err != nil {
		return &mutationNotSent{cause: fmt.Errorf("无法创建 Genbu 操作请求")}
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "genbu/0.2.2")
	request.Header.Set("X-Token", token)
	request.Header.Set("App-Id", appID)
	request.Header.Set("System-Code", systemCode)
	// Preserve transport admission and prevent body replay and redirects.
	request.GetBody = nil
	httpClient := *client.httpClient
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	response, err := httpClient.Do(request)
	if err != nil {
		var notSent RequestNotSentError
		if errors.As(err, &notSent) {
			return notSent
		}
		return unknown
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != http.StatusRequestTimeout {
		return fmt.Errorf("%w（HTTP %d）", rejected, response.StatusCode)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return unknown
	}
	const maxReceiptBytes = 64 << 10
	content, err := io.ReadAll(io.LimitReader(response.Body, maxReceiptBytes+1))
	if err != nil || len(content) > maxReceiptBytes {
		return unknown
	}
	var receipt struct {
		Code json.Number `json:"code"`
	}
	if err := json.Unmarshal(content, &receipt); err != nil {
		return unknown
	}
	code, err := receipt.Code.Int64()
	if err != nil {
		return unknown
	}
	if code != 20000 {
		return fmt.Errorf("%w（业务码 %d）", rejected, code)
	}
	return nil
}
