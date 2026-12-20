package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/tools"

	codeeditor "github.com/egoist/mygo/ui/editor"
)

type jsonToolState struct {
	viewSource             string
	sourceSnapshot         string
	sourceIndex            *jsonTextIndex
	projection             jsonTextProjection
	projectionKey          jsonProjectionKey
	projectionReady        bool
	projectionRevision     uint64
	folded                 map[string]bool
	foldRevision           uint64
	finding                bool
	findQuery              string
	lastFindQuery          string
	findIndex              int
	findChanged            bool
	lines                  jsonNativeLines
	scroll                 struct{ X, Y float32 }
	native                 codeeditor.State
	nativeSource           string
	nativeVersion          uint64
	nativeIndex            *jsonTextIndex
	nativeIndexVersion     uint64
	foldCache              map[int]tools.JSONSourceNode
	foldCacheProjection    uint64
	gutterLines            []int
	gutterLinesProjection  uint64
	sourceMatches          jsonMatchCache
	projectedMatches       jsonProjectedMatchCache
	findHighlightsReady    bool
	findHighlightsRevision uint64
	findHighlightsQuery    string
	findHighlightsCurrent  int
	history                []jsonEditorSnapshot
	historyIndex           int
	historyReady           bool
	lastSelection          jsonEditorSnapshot
	pendingSelection       bool
	pendingFocus           bool
	selectionStart         int
	selectionEnd           int
}

// toolPageState keeps the developer tools independent from the legacy task
// input map. Revisions are carried through asynchronous actions so an old
// response can never replace a newer edit.
type toolPageState struct {
	toolViewProjections map[*toolViewProjection]struct{}
	activeTab           string
	base64Tool          base64ToolState
	qrTool              qrToolState
	textCountTool       textCountToolState

	jsonSource             string
	jsonDoc                tools.JSONDocument
	jsonValid              bool
	jsonPending            bool
	jsonError              string
	jsonErrorLine          int
	jsonErrorColumn        int
	jsonEditor             jsonToolState
	jsonRevision           uint64
	jsonParseRevision      uint64
	jsonValidationCancel   context.CancelFunc
	jsonErrorLocatePending bool

	timeInput    string
	timeZone     string
	timeUnit     string
	timeResult   tools.TimeConversion
	timeHasData  bool
	timePending  bool
	timeError    string
	timeRevision uint64
	timeCancel   context.CancelFunc

	diffLeft                string
	diffRight               string
	diffJSONMode            bool
	diffJSONIgnore          string
	diffJSONResult          tools.JSONDiffResult
	diffOptions             tools.DiffOptions
	diffAuto                bool
	diffHideInputs          bool
	diffWrap                bool
	diffNative              *diffNativeViewState
	diffInputHistory        [2]diffInputHistory
	diffCollapseEqual       bool
	diffExpandedEqual       map[int]bool
	diffResult              tools.DiffResult
	diffHasData             bool
	diffPending             bool
	diffError               string
	diffRevision            uint64
	diffCancel              context.CancelFunc
	diffActiveHunk          int
	diffScrollRow           int
	diffScrollPending       bool
	diffOutputRevision      uint64
	diffSplitRatio          float32
	diffSharedScrollSide    int
	diffObservedScrollY     [2]float64
	diffObservedScrollX     [2]float32
	diffObservedScrollReady bool

	portFilter           string
	portInputError       string
	portItems            []tools.PortProcess
	portShowTCP          bool
	portShowUDP          bool
	portSelected         int
	portConfirm          bool
	portHasQuery         bool
	portRequest          uint64
	portFilterRevision   uint64
	portLastStatus       string
	portLastMessage      string
	portStoppingPID      int
	portStopSequence     uint64
	portStoppingSequence uint64
}

func newToolPageState(source string) *toolPageState {
	state := &toolPageState{
		activeTab:         "JSON",
		jsonSource:        source,
		timeZone:          "Asia/Shanghai",
		timeUnit:          "AUTO",
		diffOptions:       tools.DiffOptions{ContextLines: 3},
		diffAuto:          true,
		diffWrap:          true,
		diffSplitRatio:    0.5,
		diffCollapseEqual: true,
		diffExpandedEqual: make(map[int]bool),
		portItems:         []tools.PortProcess{},
		portShowTCP:       true,
		portShowUDP:       true,
		portSelected:      -1,
	}
	state.jsonRevision = 1
	initializeJSONEditor(state)
	state.validateJSON(source)
	return state
}

func (s *app) ensureToolState() *toolPageState {
	if s.toolsUnit.state.tools == nil {
		s.toolsUnit.state.tools = newToolPageState(s.toolsUnit.state.json)
	}
	return s.toolsUnit.state.tools
}

func (s *app) queueJSONValidation() {
	state := s.ensureToolState()
	s.cancelDeveloperToolJob("tool.json")
	if state.jsonValidationCancel != nil {
		state.jsonValidationCancel()
		state.jsonValidationCancel = nil
	}
	state.jsonRevision++
	revision, source := state.jsonRevision, state.jsonSource
	state.jsonDoc = tools.JSONDocument{}
	state.jsonParseRevision++
	state.jsonErrorLocatePending = false
	state.jsonError = ""
	state.jsonErrorLine, state.jsonErrorColumn = 0, 0
	if strings.TrimSpace(source) == "" {
		state.jsonPending = false
		state.jsonValid = false
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.jsonValidationCancel = cancel
	state.jsonPending = true
	state.jsonValid = false
	go func() {
		timer := time.NewTimer(260 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		doc, err := tools.ParseJSON(source)
		if s.win == nil {
			return
		}
		s.postDesktop(s.win, func() {
			defer s.publishDeveloperToolsView()
			if s.toolsUnit.state.tools != state || state.jsonRevision != revision || state.jsonSource != source || ctx.Err() != nil {
				return
			}
			if err != nil {
				state.jsonDoc = tools.JSONDocument{}
				state.jsonParseRevision++
				state.jsonValid = false
				state.jsonPending = false
				state.setJSONError(err)
				return
			}
			state.jsonDoc = doc
			state.jsonParseRevision++
			state.jsonValid = true
			state.jsonPending = false
			state.jsonError = ""
		})
	}()
}

func (s *app) queueTimeConversion() {
	state := s.ensureToolState()
	s.cancelDeveloperToolJob("tool.time")
	if state.timeCancel != nil {
		state.timeCancel()
		state.timeCancel = nil
	}
	state.timeRevision++
	revision, source, unit, zone := state.timeRevision, state.timeInput, state.timeUnit, state.timeZone
	state.timeError = ""
	if tools.TimeInputBlank(source) {
		state.timeHasData = false
		state.timePending = false
		return
	}
	state.timeHasData = false
	state.timePending = true
	ctx, cancel := context.WithCancel(context.Background())
	state.timeCancel = cancel
	go func() {
		timer := time.NewTimer(300 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		result, err := tools.ConvertTime(source, unit, zone)
		if s.win == nil {
			return
		}
		s.postDesktop(s.win, func() {
			defer s.publishDeveloperToolsView()
			if s.toolsUnit.state.tools != state || state.timeRevision != revision || state.timeInput != source || state.timeZone != zone || ctx.Err() != nil {
				return
			}
			state.timePending = false
			state.timeCancel = nil
			if err != nil {
				state.timeHasData = false
				state.timeError = err.Error()
				return
			}
			state.timeResult = result
			state.timeHasData = true
			state.timeError = ""
		})
	}()
}

func (s *app) queueDiff() {
	state := s.ensureToolState()
	s.cancelDeveloperToolJob("tool.diff")
	state.diffRevision++
	revision, left, right, options := state.diffRevision, state.diffLeft, state.diffRight, state.diffOptions
	jsonMode, ignore := state.diffJSONMode, state.diffJSONIgnore
	state.diffHasData = false
	state.diffJSONResult = tools.JSONDiffResult{}
	state.diffPending = false
	state.diffError = ""
	state.diffExpandedEqual = make(map[int]bool)
	state.diffActiveHunk = 0
	if state.diffCancel != nil {
		state.diffCancel()
		state.diffCancel = nil
	}
	hasInputs := left != "" || right != ""
	if jsonMode {
		hasInputs = strings.TrimSpace(left) != "" && strings.TrimSpace(right) != ""
	}
	if !state.diffAuto || !hasInputs {
		return
	}
	state.diffPending = true
	ctx, cancel := context.WithCancel(context.Background())
	state.diffCancel = cancel
	go func() {
		timer := time.NewTimer(280 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var result tools.DiffResult
		var jsonResult tools.JSONDiffResult
		var err error
		if jsonMode {
			jsonResult, err = tools.CompareJSON(ctx, left, right, ignore)
		} else {
			result, err = tools.CompareText(ctx, left, right, options)
		}
		if s.win == nil {
			return
		}
		s.postDesktop(s.win, func() {
			defer s.publishDeveloperToolsView()
			if s.toolsUnit.state.tools != state || state.diffRevision != revision || state.diffLeft != left || state.diffRight != right ||
				state.diffJSONMode != jsonMode || (jsonMode && state.diffJSONIgnore != ignore) || ctx.Err() != nil {
				return
			}
			state.diffPending = false
			state.diffCancel = nil
			if err != nil {
				state.diffError = err.Error()
				state.diffHasData = false
				return
			}
			state.diffResult = result
			state.diffJSONResult = jsonResult
			state.diffHasData = true
			state.diffOutputRevision = revision
			state.diffError = ""
		})
	}()
}

func (s *toolPageState) handleResult(action application.Action, result application.ActionResult) {
	switch action.Kind {
	case "tool.json":
		if payloadUint64(action.Payload, "revision") != s.jsonRevision {
			return
		}
		if s.jsonValidationCancel != nil {
			s.jsonValidationCancel()
			s.jsonValidationCancel = nil
		}
		s.commitProgrammaticJSONSource(result.Text)
		s.jsonRevision++
		s.jsonErrorLocatePending = false
		s.validateJSON(result.Text)
	case "tool.time":
		if payloadUint64(action.Payload, "revision") != s.timeRevision {
			return
		}
		s.timePending = false
		if converted, ok := actionData[tools.TimeConversion](result.Data); ok {
			s.timeResult = converted
			s.timeHasData = true
			s.timeError = ""
		}
	case "tool.diff":
		if payloadUint64(action.Payload, "revision") != s.diffRevision || (action.Payload["mode"] == application.JSONDiffMode) != s.diffJSONMode {
			return
		}
		s.diffPending = false
		if s.diffJSONMode {
			if compared, ok := actionData[tools.JSONDiffResult](result.Data); ok {
				s.diffJSONResult = compared
				s.diffHasData = true
				s.diffError = ""
				s.diffOutputRevision = s.diffRevision
			}
		} else if compared, ok := actionData[tools.DiffResult](result.Data); ok {
			s.diffResult = compared
			s.diffHasData = true
			s.diffError = ""
			s.diffOutputRevision = s.diffRevision
			s.diffExpandedEqual = make(map[int]bool)
			s.diffActiveHunk = 0
		}
	case "tool.ports":
		if payloadUint64(action.Payload, "request") != s.portRequest || payloadUint64(action.Payload, "filterRevision") != s.portFilterRevision {
			return
		}
		items, err := actionDataSlice[tools.PortProcess](result.Data)
		if err != nil {
			s.portItems = []tools.PortProcess{}
			s.portSelected = -1
			s.portConfirm = false
			s.portLastMessage = "端口结果无法读取：" + err.Error()
			return
		}
		s.portItems = items
		s.portSelected = -1
		s.portConfirm = false
		s.portHasQuery = true
		s.portLastStatus = ""
		s.portLastMessage = ""
	case "tool.port-stop":
		item, validIdentity := actionData[tools.PortProcess](action.Payload)
		if !validIdentity {
			return
		}
		stopRequest := payloadUint64(action.Payload, "stopRequest")
		if stopRequest != 0 && stopRequest != s.portStoppingSequence {
			return
		}
		outcome, ok := actionData[tools.PortTerminationResult](result.Data)
		if !ok || outcome.Status == "" {
			s.portLastStatus = "UNKNOWN"
			s.portLastMessage = firstNonEmpty(result.Message, "停止结果未包含状态，请刷新端口确认。")
			s.portConfirm = false
			s.clearPortStopping(item, stopRequest)
			return
		}
		if payloadUint64(action.Payload, "request") == s.portRequest && payloadUint64(action.Payload, "filterRevision") == s.portFilterRevision {
			s.portItems = outcome.Processes
			if s.portItems == nil {
				s.portItems = []tools.PortProcess{}
			}
			s.portSelected = -1
			s.portHasQuery = true
		}
		s.portConfirm = false
		s.portLastStatus = outcome.Status
		s.portLastMessage = firstNonEmpty(outcome.Message, result.Message, "停止操作已返回结果。")
		s.clearPortStopping(item, stopRequest)
	}
}

func (s *toolPageState) clearPortStopping(item tools.PortProcess, sequence uint64) {
	if sequence == 0 || sequence == s.portStoppingSequence {
		if s.portStoppingPID == item.PID {
			s.portStoppingPID = 0
			s.portStoppingSequence = 0
		}
	}
}

func (s *toolPageState) validateJSON(source string) {
	s.jsonParseRevision++
	if strings.TrimSpace(source) == "" {
		s.jsonDoc = tools.JSONDocument{}
		s.jsonPending = false
		s.jsonValid = false
		s.jsonError = ""
		s.jsonErrorLine, s.jsonErrorColumn = 0, 0
		return
	}
	doc, err := tools.ParseJSON(source)
	s.jsonPending = false
	if err != nil {
		s.jsonDoc = tools.JSONDocument{}
		s.jsonValid = false
		s.setJSONError(err)
		return
	}
	s.jsonDoc = doc
	s.jsonValid = true
	s.jsonError = ""
	s.jsonErrorLine, s.jsonErrorColumn = 0, 0
}

func (s *toolPageState) setJSONError(err error) {
	s.jsonError = err.Error()
	s.jsonErrorLine, s.jsonErrorColumn = 0, 0
	var detail *tools.JSONError
	if errors.As(err, &detail) {
		s.jsonErrorLine, s.jsonErrorColumn = detail.Line, detail.Column
	}
}

func (s *toolPageState) cancelWork() {
	s.base64Tool.invalidate()
	s.qrTool.invalidate()
	s.textCountTool.work.invalidate()
	if s.jsonValidationCancel != nil {
		s.jsonValidationCancel()
		s.jsonValidationCancel = nil
	}
	s.jsonPending = false
	if s.timeCancel != nil {
		s.timeCancel()
		s.timeCancel = nil
	}
	s.timePending = false
	if s.diffCancel != nil {
		s.diffCancel()
		s.diffCancel = nil
	}
	s.diffPending = false
}

func actionData[T any](data any) (T, bool) {
	if data == nil {
		var zero T
		return zero, false
	}
	value, err := application.ResultData[T](application.ActionResult{Data: data})
	return value, err == nil
}

func actionDataSlice[T any](data any) ([]T, error) {
	if data == nil {
		return []T{}, nil
	}
	values, err := application.ResultData[[]T](application.ActionResult{Data: data})
	if err != nil {
		return nil, err
	}
	if values == nil {
		values = []T{}
	}
	return values, nil
}

func payloadUint64(payload map[string]any, key string) uint64 {
	switch value := payload[key].(type) {
	case int:
		if value > 0 {
			return uint64(value)
		}
	case int64:
		if value > 0 {
			return uint64(value)
		}
	case uint64:
		return value
	case uint:
		return uint64(value)
	case float64:
		if value > 0 {
			return uint64(value)
		}
	case json.Number:
		if value, err := value.Int64(); err == nil && value > 0 {
			return uint64(value)
		}
	}
	return 0
}

func samePortProcess(left, right tools.PortProcess) bool {
	return left.Protocol == right.Protocol && left.Address == right.Address && left.Port == right.Port &&
		left.PID == right.PID && left.StartedAt == right.StartedAt && left.Path == right.Path
}

func (s *toolPageState) currentTime() time.Time { return time.Now() }
