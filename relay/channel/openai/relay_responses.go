package openai

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

const responsesFallbackTextMaxBytes = 1 << 20

const maxRemoteCompactionStreamBytes = 8 << 20

const (
	responsesCompletedImageGenerationCallsKey = "responses_completed_image_generation_calls"
	responsesCompletedWebSearchCallCountKey   = "responses_completed_web_search_call_count"
	responsesCompletedFileSearchCallCountKey  = "responses_completed_file_search_call_count"
	responsesObservedImageGenerationCallsKey  = "responses_observed_image_generation_calls"
	responsesObservedWebSearchCallCountKey    = "responses_observed_web_search_call_count"
	responsesObservedFileSearchCallCountKey   = "responses_observed_file_search_call_count"
	responsesObservedWebSearchCallIDsKey      = "responses_observed_web_search_call_ids"
	responsesObservedFileSearchCallIDsKey     = "responses_observed_file_search_call_ids"
	responsesCompletedOutputFinalizedKey      = "responses_completed_output_finalized"
)

type responsesOutputToolCallCounts struct {
	imageGeneration int
	webSearch       int
	fileSearch      int
	imageCalls      []responsesImageGenerationCallSpec
}

type responsesImageGenerationCallSpec struct {
	ID      string
	Quality string
	Size    string
}

type responsesImageGenerationCallTracker struct {
	ByID         map[string][]responsesImageGenerationCallSpec
	BySpec       map[string]int
	ConsumedByID map[string][]responsesImageGenerationCallSpec
}

func appendResponsesFallbackText(builder *strings.Builder, delta string) bool {
	if builder == nil || delta == "" {
		return false
	}
	remaining := responsesFallbackTextMaxBytes - builder.Len()
	if remaining <= 0 {
		return true
	}
	if len(delta) <= remaining {
		builder.WriteString(delta)
		return false
	}
	for _, r := range delta {
		size := utf8.RuneLen(r)
		if size < 0 {
			size = len(string(r))
		}
		if size > remaining {
			return true
		}
		builder.WriteRune(r)
		remaining -= size
	}
	return false
}

func ensureResponsesBuiltInTools(info *relaycommon.RelayInfo) map[string]*relaycommon.BuildInToolInfo {
	if info == nil {
		return nil
	}
	if info.ResponsesUsageInfo == nil {
		info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{}
	}
	if info.ResponsesUsageInfo.BuiltInTools == nil {
		info.ResponsesUsageInfo.BuiltInTools = make(map[string]*relaycommon.BuildInToolInfo)
	}
	return info.ResponsesUsageInfo.BuiltInTools
}

func isExpectedResponsesToolDefinition(toolType string) bool {
	switch toolType {
	case "",
		"function",
		"custom",
		"tool_search",
		"namespace",
		dto.BuildInToolFileSearch:
		return true
	default:
		return false
	}
}

func logUnhandledResponsesToolType(c *gin.Context, toolType string) {
	if isExpectedResponsesToolDefinition(toolType) {
		return
	}
	logger.LogDebug(c, fmt.Sprintf("untracked responses tool type: %s", toolType))
}

func countResponsesBuiltInToolCall(info *relaycommon.RelayInfo, toolType string, tool map[string]any) bool {
	_, ok := countResponsesBuiltInToolCallWithSpec(info, toolType, tool)
	return ok
}

func countResponsesBuiltInToolCallWithSpec(info *relaycommon.RelayInfo, toolType string, tool map[string]any) (responsesImageGenerationCallSpec, bool) {
	builtInTools := ensureResponsesBuiltInTools(info)
	if builtInTools == nil {
		return responsesImageGenerationCallSpec{}, false
	}
	canonicalToolType, ok := relaycommon.CanonicalResponsesBuiltInToolType(toolType)
	if !ok {
		return responsesImageGenerationCallSpec{}, false
	}
	incomingToolInfo := newBuiltInToolInfo(canonicalToolType, tool)
	buildToolinfo, ok := builtInTools[canonicalToolType]
	if !ok || buildToolinfo == nil {
		if incomingToolInfo == nil {
			return responsesImageGenerationCallSpec{}, false
		}
		incomingToolInfo.CallCount = 1
		effectiveSpec := imageGenerationCallSpecFromTool(tool, incomingToolInfo.Quality, incomingToolInfo.Size)
		if canonicalToolType == dto.BuildInToolImageGeneration {
			recordImageGenerationCall(incomingToolInfo, incomingToolInfo.Quality, incomingToolInfo.Size)
		}
		builtInTools[canonicalToolType] = incomingToolInfo
		return effectiveSpec, true
	}
	previousCallCount := buildToolinfo.CallCount
	mergeResponsesBuiltInToolFields(buildToolinfo, incomingToolInfo)
	buildToolinfo.CallCount++
	effectiveSpec := imageGenerationCallSpecFromTool(tool, "", "")
	if canonicalToolType == dto.BuildInToolImageGeneration {
		quality, size := effectiveImageGenerationCallSpec(buildToolinfo, incomingToolInfo)
		recordImageGenerationCall(buildToolinfo, quality, size)
		effectiveSpec.Quality = quality
		effectiveSpec.Size = size
		if previousCallCount == 0 && (incomingToolInfo.Quality != "" || incomingToolInfo.Size != "") {
			buildToolinfo.Quality = quality
			buildToolinfo.Size = size
		}
	}
	return effectiveSpec, true
}

func mergeResponsesBuiltInToolInfo(info *relaycommon.RelayInfo, toolType string, tool map[string]any) bool {
	builtInTools := ensureResponsesBuiltInTools(info)
	if builtInTools == nil {
		return false
	}
	canonicalToolType, ok := relaycommon.CanonicalResponsesBuiltInToolType(toolType)
	if !ok {
		return false
	}
	incomingToolInfo := newBuiltInToolInfo(canonicalToolType, tool)
	if incomingToolInfo == nil {
		return false
	}
	buildToolinfo, ok := builtInTools[canonicalToolType]
	if !ok || buildToolinfo == nil {
		builtInTools[canonicalToolType] = incomingToolInfo
		return true
	}
	mergeResponsesBuiltInToolFields(buildToolinfo, incomingToolInfo)
	return true
}

func mergeResponsesBuiltInToolFields(target *relaycommon.BuildInToolInfo, incoming *relaycommon.BuildInToolInfo) {
	if target == nil || incoming == nil {
		return
	}
	if target.ToolName == "" {
		target.ToolName = incoming.ToolName
	}
	// Search size priority: explicit request value, response tool value, then medium default.
	if target.SearchContextSize == "" {
		target.SearchContextSize = incoming.SearchContextSize
		target.DefaultSearchSize = incoming.DefaultSearchSize
	} else if target.DefaultSearchSize && !incoming.DefaultSearchSize && incoming.SearchContextSize != "" {
		target.SearchContextSize = incoming.SearchContextSize
		target.DefaultSearchSize = false
	}
	if target.Quality == "" {
		target.Quality = incoming.Quality
	}
	if target.Size == "" {
		target.Size = incoming.Size
	}
}

func recordImageGenerationCall(tool *relaycommon.BuildInToolInfo, quality string, size string) {
	if tool == nil {
		return
	}
	if tool.ImageCalls == nil {
		tool.ImageCalls = make(map[string]int)
	}
	tool.ImageCalls[relaycommon.ImageGenerationCallKey(quality, size)]++
}

func imageGenerationCallSpecFromOutput(output *dto.ResponsesOutput) responsesImageGenerationCallSpec {
	if output == nil {
		return responsesImageGenerationCallSpec{}
	}
	return responsesImageGenerationCallSpec{
		ID:      strings.TrimSpace(output.ID),
		Quality: output.Quality,
		Size:    output.Size,
	}
}

func imageGenerationCallSpecFromTool(tool map[string]any, quality string, size string) responsesImageGenerationCallSpec {
	return responsesImageGenerationCallSpec{
		ID:      builtInToolValue(tool, "id"),
		Quality: quality,
		Size:    size,
	}
}

func imageGenerationSpecKey(spec responsesImageGenerationCallSpec) string {
	return relaycommon.ImageGenerationCallKey(spec.Quality, spec.Size)
}

func completedImageGenerationCallSpec(completed responsesImageGenerationCallSpec, observed responsesImageGenerationCallSpec) responsesImageGenerationCallSpec {
	if completed.ID == "" {
		completed.ID = observed.ID
	}
	if completed.Quality == "" {
		completed.Quality = observed.Quality
	}
	if completed.Size == "" {
		completed.Size = observed.Size
	}
	return completed
}

func responsesImageGenerationCallTrackerFor(c *gin.Context, key string) *responsesImageGenerationCallTracker {
	if c == nil {
		return nil
	}
	if tracker := responsesImageGenerationCallTrackerFromContext(c, key); tracker != nil {
		return tracker
	}
	tracker := &responsesImageGenerationCallTracker{
		ByID:         make(map[string][]responsesImageGenerationCallSpec),
		BySpec:       make(map[string]int),
		ConsumedByID: make(map[string][]responsesImageGenerationCallSpec),
	}
	c.Set(key, tracker)
	return tracker
}

func responsesImageGenerationCallTrackerFromContext(c *gin.Context, key string) *responsesImageGenerationCallTracker {
	if c == nil {
		return nil
	}
	if value, exists := c.Get(key); exists {
		if tracker, ok := value.(*responsesImageGenerationCallTracker); ok && tracker != nil {
			return tracker
		}
	}
	return nil
}

func addResponsesImageGenerationCall(c *gin.Context, key string, spec responsesImageGenerationCallSpec) {
	tracker := responsesImageGenerationCallTrackerFor(c, key)
	if tracker == nil {
		return
	}
	if spec.ID != "" {
		tracker.ByID[spec.ID] = append(tracker.ByID[spec.ID], spec)
	}
	tracker.BySpec[imageGenerationSpecKey(spec)]++
}

func hasResponsesImageGenerationCallID(c *gin.Context, key string, id string) bool {
	if id == "" {
		return false
	}
	tracker := responsesImageGenerationCallTrackerFromContext(c, key)
	if tracker == nil {
		return false
	}
	return len(tracker.ByID[id]) > 0
}

func consumeResponsesImageGenerationCall(c *gin.Context, key string, spec responsesImageGenerationCallSpec) (responsesImageGenerationCallSpec, bool) {
	tracker := responsesImageGenerationCallTrackerFor(c, key)
	if tracker == nil {
		return responsesImageGenerationCallSpec{}, false
	}
	if spec.ID != "" {
		if specs := tracker.ByID[spec.ID]; len(specs) > 0 {
			index := selectResponsesImageGenerationSpecIndex(specs, spec)
			observed := specs[index]
			consumeResponsesImageGenerationIDAt(tracker, spec.ID, index, true)
			return observed, true
		}
		if consumedSpec, ok := lookupConsumedResponsesImageGenerationID(tracker, spec.ID, spec); ok {
			return consumedSpec, true
		}
	}
	specKey := imageGenerationSpecKey(spec)
	if tracker.BySpec[specKey] > 0 {
		if observed, ok := consumeResponsesImageGenerationIDForSpec(tracker, specKey); ok {
			return observed, true
		}
		tracker.BySpec[specKey]--
		if tracker.BySpec[specKey] == 0 {
			delete(tracker.BySpec, specKey)
		}
		return spec, true
	}
	if spec.ID != "" && spec.Quality == "" && spec.Size == "" {
		if observed, ok := consumeResponsesImageGenerationOnlyKnownSpec(tracker, spec.ID); ok {
			return observed, true
		}
	}
	if spec.ID == "" && (spec.Quality != "" || spec.Size != "") {
		if observed, ok := consumeResponsesImageGenerationEmptySpecForKnownSpec(tracker, spec); ok {
			return observed, true
		}
	}
	return responsesImageGenerationCallSpec{}, false
}

func consumeResponsesImageGenerationOnlyKnownSpec(tracker *responsesImageGenerationCallTracker, bindID string) (responsesImageGenerationCallSpec, bool) {
	if tracker == nil {
		return responsesImageGenerationCallSpec{}, false
	}
	for _, specs := range tracker.ByID {
		for _, candidate := range specs {
			if candidate.Quality == "" && candidate.Size == "" {
				continue
			}
			return responsesImageGenerationCallSpec{}, false
		}
	}
	var matchedSpec responsesImageGenerationCallSpec
	for specKey, count := range tracker.BySpec {
		if count <= 0 || specKey == relaycommon.ImageGenerationCallKey("", "") {
			continue
		}
		if count > 1 || matchedSpec.Quality != "" || matchedSpec.Size != "" {
			return responsesImageGenerationCallSpec{}, false
		}
		quality, size := relaycommon.SplitImageGenerationCallKey(specKey)
		matchedSpec = responsesImageGenerationCallSpec{Quality: quality, Size: size}
	}
	if matchedSpec.Quality != "" || matchedSpec.Size != "" {
		specKey := imageGenerationSpecKey(matchedSpec)
		tracker.BySpec[specKey]--
		if tracker.BySpec[specKey] == 0 {
			delete(tracker.BySpec, specKey)
		}
		if bindID != "" {
			tracker.ConsumedByID[bindID] = append(tracker.ConsumedByID[bindID], matchedSpec)
		}
		return matchedSpec, true
	}
	return responsesImageGenerationCallSpec{}, false
}

func consumeResponsesImageGenerationIDAt(tracker *responsesImageGenerationCallTracker, id string, index int, remember bool) responsesImageGenerationCallSpec {
	specs := tracker.ByID[id]
	observed := specs[index]
	specs = append(specs[:index], specs[index+1:]...)
	if len(specs) == 0 {
		delete(tracker.ByID, id)
	} else {
		tracker.ByID[id] = specs
	}
	decrementResponsesImageGenerationSpec(tracker, observed)
	if remember {
		tracker.ConsumedByID[id] = append(tracker.ConsumedByID[id], observed)
	}
	return observed
}

func decrementResponsesImageGenerationSpec(tracker *responsesImageGenerationCallTracker, spec responsesImageGenerationCallSpec) {
	if tracker == nil {
		return
	}
	specKey := imageGenerationSpecKey(spec)
	if tracker.BySpec[specKey] <= 0 {
		return
	}
	tracker.BySpec[specKey]--
	if tracker.BySpec[specKey] == 0 {
		delete(tracker.BySpec, specKey)
	}
}

func consumeResponsesImageGenerationIDForSpec(tracker *responsesImageGenerationCallTracker, specKey string) (responsesImageGenerationCallSpec, bool) {
	if tracker == nil || specKey == "" {
		return responsesImageGenerationCallSpec{}, false
	}
	for id, specs := range tracker.ByID {
		for index, candidate := range specs {
			if imageGenerationSpecKey(candidate) != specKey {
				continue
			}
			return consumeResponsesImageGenerationIDAt(tracker, id, index, true), true
		}
	}
	return responsesImageGenerationCallSpec{}, false
}

func consumeResponsesImageGenerationEmptySpecForKnownSpec(tracker *responsesImageGenerationCallTracker, knownSpec responsesImageGenerationCallSpec) (responsesImageGenerationCallSpec, bool) {
	if tracker == nil {
		return responsesImageGenerationCallSpec{}, false
	}
	matchedID := ""
	matchedIndex := -1
	matchedCount := 0
	for id, specs := range tracker.ByID {
		for index, candidate := range specs {
			if candidate.Quality != "" || candidate.Size != "" {
				continue
			}
			matchedID = id
			matchedIndex = index
			matchedCount++
		}
	}
	if matchedCount == 1 {
		observed := consumeResponsesImageGenerationIDAt(tracker, matchedID, matchedIndex, false)
		remembered := observed
		remembered.Quality = knownSpec.Quality
		remembered.Size = knownSpec.Size
		tracker.ConsumedByID[matchedID] = append(tracker.ConsumedByID[matchedID], remembered)
		return observed, true
	}
	return responsesImageGenerationCallSpec{}, false
}

func lookupConsumedResponsesImageGenerationID(tracker *responsesImageGenerationCallTracker, id string, spec responsesImageGenerationCallSpec) (responsesImageGenerationCallSpec, bool) {
	if tracker == nil || id == "" {
		return responsesImageGenerationCallSpec{}, false
	}
	specs := tracker.ConsumedByID[id]
	if len(specs) == 0 {
		return responsesImageGenerationCallSpec{}, false
	}
	// Responses output item IDs are unique within a response. Keep consumed IDs as
	// a dedupe set; callers treat a match as already accounted and skip billing.
	index := selectResponsesImageGenerationSpecIndex(specs, spec)
	return specs[index], true
}

func selectResponsesImageGenerationSpecIndex(specs []responsesImageGenerationCallSpec, spec responsesImageGenerationCallSpec) int {
	if len(specs) <= 1 {
		return 0
	}
	if spec.Quality != "" || spec.Size != "" {
		specKey := imageGenerationSpecKey(spec)
		for index, candidate := range specs {
			if imageGenerationSpecKey(candidate) == specKey {
				return index
			}
		}
		for index, candidate := range specs {
			if candidate.Quality == "" && candidate.Size == "" {
				return index
			}
		}
	}
	return 0
}

func drainResponsesImageGenerationCalls(c *gin.Context, key string) []responsesImageGenerationCallSpec {
	tracker := responsesImageGenerationCallTrackerFromContext(c, key)
	if tracker == nil {
		return nil
	}
	var drained []responsesImageGenerationCallSpec
	byIDSpecCounts := make(map[string]int)
	for _, specs := range tracker.ByID {
		for _, spec := range specs {
			drained = append(drained, spec)
			byIDSpecCounts[imageGenerationSpecKey(spec)]++
		}
	}
	for specKey, count := range tracker.BySpec {
		count -= byIDSpecCounts[specKey]
		if count <= 0 {
			continue
		}
		quality, size := relaycommon.SplitImageGenerationCallKey(specKey)
		for range count {
			drained = append(drained, responsesImageGenerationCallSpec{
				Quality: quality,
				Size:    size,
			})
		}
	}
	c.Set(key, &responsesImageGenerationCallTracker{
		ByID:         make(map[string][]responsesImageGenerationCallSpec),
		BySpec:       make(map[string]int),
		ConsumedByID: make(map[string][]responsesImageGenerationCallSpec),
	})
	return drained
}

func reconcileImageGenerationCallSpec(info *relaycommon.RelayInfo, previous responsesImageGenerationCallSpec, next responsesImageGenerationCallSpec) bool {
	if info == nil || info.ResponsesUsageInfo == nil || info.ResponsesUsageInfo.BuiltInTools == nil {
		return false
	}
	if next.Quality == "" && next.Size == "" {
		return false
	}
	previousKey := imageGenerationSpecKey(previous)
	nextKey := imageGenerationSpecKey(next)
	if previousKey == nextKey {
		return true
	}
	tool := info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration]
	if tool == nil || tool.ImageCalls == nil || tool.ImageCalls[previousKey] <= 0 {
		return false
	}
	tool.ImageCalls[previousKey]--
	if tool.ImageCalls[previousKey] == 0 {
		delete(tool.ImageCalls, previousKey)
	}
	tool.ImageCalls[nextKey]++
	if tool.Quality == previous.Quality && tool.Size == previous.Size {
		tool.Quality = next.Quality
		tool.Size = next.Size
	}
	return true
}

func decrementResponsesBuiltInToolCall(info *relaycommon.RelayInfo, toolType string, count int) {
	if info == nil || info.ResponsesUsageInfo == nil || info.ResponsesUsageInfo.BuiltInTools == nil || count <= 0 {
		return
	}
	tool := info.ResponsesUsageInfo.BuiltInTools[toolType]
	if tool == nil {
		return
	}
	if tool.CallCount <= count {
		tool.CallCount = 0
		return
	}
	tool.CallCount -= count
}

func decrementResponsesImageGenerationCalls(info *relaycommon.RelayInfo, specs []responsesImageGenerationCallSpec) {
	if info == nil || info.ResponsesUsageInfo == nil || info.ResponsesUsageInfo.BuiltInTools == nil || len(specs) == 0 {
		return
	}
	tool := info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration]
	if tool == nil {
		return
	}
	for _, spec := range specs {
		if tool.CallCount > 0 {
			tool.CallCount--
		}
		if tool.ImageCalls == nil {
			continue
		}
		specKey := imageGenerationSpecKey(spec)
		if tool.ImageCalls[specKey] <= 0 {
			continue
		}
		tool.ImageCalls[specKey]--
		if tool.ImageCalls[specKey] == 0 {
			delete(tool.ImageCalls, specKey)
		}
	}
}

func refreshResponsesImageGenerationCallContext(c *gin.Context, previous responsesImageGenerationCallSpec, next responsesImageGenerationCallSpec) {
	if c == nil || !c.GetBool("image_generation_call") || (next.Quality == "" && next.Size == "") {
		return
	}
	currentQuality := c.GetString("image_generation_call_quality")
	currentSize := c.GetString("image_generation_call_size")
	if (currentQuality != "" || currentSize != "") && (currentQuality != previous.Quality || currentSize != previous.Size) {
		return
	}
	c.Set("image_generation_call_quality", next.Quality)
	c.Set("image_generation_call_size", next.Size)
}

func effectiveImageGenerationCallSpec(target *relaycommon.BuildInToolInfo, incoming *relaycommon.BuildInToolInfo) (string, string) {
	if incoming == nil {
		if target == nil {
			return "", ""
		}
		return target.Quality, target.Size
	}
	quality := incoming.Quality
	size := incoming.Size
	if quality == "" && target != nil {
		quality = target.Quality
	}
	if size == "" && target != nil {
		size = target.Size
	}
	return quality, size
}

func recordResponsesBuiltInToolUsage(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse, skipCounts responsesOutputToolCallCounts) {
	if info == nil || response == nil {
		return
	}
	observationSource := ""
	if common.GetContextKeyBool(c, constant.ContextKeyResponsesToolCapabilityObservationBridged) {
		observationSource = dto.ResponsesToolCapabilityObservationSourceBridged
	} else if info.RelayMode == relayconstant.RelayModeResponses || info.RelayMode == relayconstant.RelayModeResponsesCompact {
		observationSource = dto.ResponsesToolCapabilityObservationSourceNative
	}
	if observationSource != "" {
		common.SetContextKey(c, constant.ContextKeyResponsesToolCapabilityObservationSource, observationSource)
		observeResponsesToolCapabilityOutputs(c, response.Output)
	}
	for _, tool := range response.Tools {
		toolType := common.Interface2String(tool["type"])
		if !mergeResponsesBuiltInToolInfo(info, toolType, tool) {
			logUnhandledResponsesToolType(c, toolType)
		}
	}
	counts := countResponsesOutputToolCalls(c, info, response, skipCounts)
	reconcileObservedResponsesOutputToolCalls(c, info, response, skipCounts, counts)
	recordResponsesOutputToolCallContext(c, response, counts)
	if len(response.Output) > 0 {
		c.Set(responsesCompletedOutputFinalizedKey, true)
	}
}

func builtInToolValue(tool map[string]any, key string) string {
	if tool == nil {
		return ""
	}
	return common.Interface2String(tool[key])
}

func recordResponsesOutputToolCallContext(c *gin.Context, response *dto.OpenAIResponsesResponse, counts responsesOutputToolCallCounts) {
	if c == nil {
		return
	}
	if len(counts.imageCalls) > 0 {
		for _, spec := range counts.imageCalls {
			addResponsesImageGenerationCall(c, responsesCompletedImageGenerationCallsKey, spec)
		}
		firstSpec := counts.imageCalls[0]
		markResponsesOutputToolCallContext(c, dto.ResponsesOutputTypeImageGenerationCall, firstSpec.Quality, firstSpec.Size)
	}
	if counts.webSearch > 0 {
		addResponsesToolCallCount(c, responsesCompletedWebSearchCallCountKey, counts.webSearch)
		markResponsesOutputToolCallContext(c, dto.BuildInCallWebSearchCall, "", "")
	}
	if counts.fileSearch > 0 {
		addResponsesToolCallCount(c, responsesCompletedFileSearchCallCountKey, counts.fileSearch)
		markResponsesOutputToolCallContext(c, dto.BuildInCallFileSearchCall, "", "")
	}
}

func addResponsesToolCallCount(c *gin.Context, key string, count int) {
	if c == nil || count <= 0 {
		return
	}
	c.Set(key, c.GetInt(key)+count)
}

func consumeResponsesCompletedToolCallCount(c *gin.Context, key string) bool {
	if c == nil {
		return false
	}
	count := c.GetInt(key)
	if count <= 0 {
		return false
	}
	c.Set(key, count-1)
	return true
}

func markResponsesObservedToolCallID(c *gin.Context, key string, id string) bool {
	if c == nil || id == "" {
		return false
	}
	value, _ := c.Get(key)
	ids, _ := value.(map[string]bool)
	if ids == nil {
		ids = make(map[string]bool)
		c.Set(key, ids)
	}
	if ids[id] {
		return true
	}
	ids[id] = true
	return false
}

func observedResponsesOutputToolCallCounts(c *gin.Context) responsesOutputToolCallCounts {
	if c == nil {
		return responsesOutputToolCallCounts{}
	}
	return responsesOutputToolCallCounts{
		webSearch:  c.GetInt(responsesObservedWebSearchCallCountKey),
		fileSearch: c.GetInt(responsesObservedFileSearchCallCountKey),
	}
}

func reconcileObservedResponsesOutputToolCalls(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse, observed responsesOutputToolCallCounts, completed responsesOutputToolCallCounts) {
	if response == nil || len(response.Output) == 0 {
		return
	}
	if completed.imageGeneration > 0 {
		decrementResponsesImageGenerationCalls(info, drainResponsesImageGenerationCalls(c, responsesObservedImageGenerationCallsKey))
	}
	if completed.webSearch > 0 && observed.webSearch > completed.webSearch {
		excess := observed.webSearch - completed.webSearch
		decrementResponsesBuiltInToolCall(info, dto.BuildInToolWebSearchPreview, excess)
		c.Set(responsesObservedWebSearchCallCountKey, completed.webSearch)
	}
	if completed.fileSearch > 0 && observed.fileSearch > completed.fileSearch {
		excess := observed.fileSearch - completed.fileSearch
		decrementResponsesBuiltInToolCall(info, dto.BuildInToolFileSearch, excess)
		c.Set(responsesObservedFileSearchCallCountKey, completed.fileSearch)
	}
}

func markResponsesOutputToolCallContext(c *gin.Context, itemType string, quality string, size string) {
	if c == nil {
		return
	}
	switch itemType {
	case dto.ResponsesOutputTypeImageGenerationCall:
		if c.GetBool("image_generation_call") {
			return
		}
		c.Set("image_generation_call", true)
		c.Set("image_generation_call_quality", quality)
		c.Set("image_generation_call_size", size)
	case dto.BuildInCallWebSearchCall:
		c.Set("web_search_call", true)
	case dto.BuildInCallFileSearchCall:
		c.Set("file_search_call", true)
	}
}

func isResponsesCompactionOutputType(itemType string) bool {
	switch itemType {
	case dto.ResponsesOutputTypeCompaction, dto.ResponsesOutputTypeCompactionSummary, dto.ResponsesOutputTypeContextCompaction:
		return true
	default:
		return false
	}
}

func isRemoteResponsesCompactionRequest(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	request, ok := info.Request.(*dto.OpenAIResponsesRequest)
	return ok && request.HasCompactionTrigger()
}

func remoteCompactionFirstDataEventTimeout(c *gin.Context, info *relaycommon.RelayInfo) time.Duration {
	if c == nil || c.Request == nil || info == nil || info.ChannelMeta == nil ||
		info.ChannelType != constant.ChannelTypeOpenAI ||
		info.ChannelOtherSettings.HasDisabledResponsesCompact() ||
		!isRemoteResponsesCompactionRequest(info) ||
		!codexBetaFeatureValuesContain(c.Request.Header.Values("X-Codex-Beta-Features"), "remote_compaction_v2") {
		return 0
	}
	request, ok := info.Request.(*dto.OpenAIResponsesRequest)
	if !ok {
		return 0
	}
	hasRemoteCompactionInput, err := service.HasRemoteResponsesCompactionInput(relaycommon.GinRequestContext(c), *request)
	if err != nil || hasRemoteCompactionInput {
		// Opaque upstream state cannot be recovered by the local synthetic path.
		return 0
	}
	return info.ChannelOtherSettings.ResponsesRemoteCompactionFirstDataTimeout()
}

func validateRemoteResponsesCompactionOutput(output []dto.ResponsesOutput) error {
	compactionCount := 0
	for _, item := range output {
		if !isResponsesCompactionOutputType(item.Type) {
			continue
		}
		compactionCount++
		var encryptedContent string
		if err := common.Unmarshal(item.EncryptedContent, &encryptedContent); err != nil || strings.TrimSpace(encryptedContent) == "" {
			return errors.New("provider returned malformed remote compaction output: compaction output has no encrypted content")
		}
	}
	if compactionCount != 1 {
		return fmt.Errorf("provider returned malformed remote compaction output: expected exactly one compaction output, got %d", compactionCount)
	}
	return nil
}

func validateRemoteResponsesCompactionResponse(response *dto.OpenAIResponsesResponse) error {
	if response == nil {
		return errors.New("provider returned malformed remote compaction response: response object is missing")
	}
	status := strings.TrimSpace(common.JsonRawMessageToString(response.Status))
	if status != "" && !strings.EqualFold(status, "completed") {
		return fmt.Errorf("provider returned malformed remote compaction response: remote responses compaction response is %s", status)
	}
	return nil
}

func validateRemoteResponsesCompactionTerminal(eventType string, response *dto.OpenAIResponsesResponse) error {
	if eventType != "response.completed" {
		return fmt.Errorf("remote responses compaction stream ended with %s instead of response.completed", eventType)
	}
	if response == nil {
		return fmt.Errorf("upstream responses stream returned %s without a response object", eventType)
	}
	return validateRemoteResponsesCompactionResponse(response)
}

func markResponsesCompactionOutputContext(c *gin.Context, item *dto.ResponsesOutput) bool {
	if item == nil || !isResponsesCompactionOutputType(item.Type) {
		return false
	}
	common.SetContextKey(c, constant.ContextKeyResponsesCompactionOutput, true)
	return true
}

// responsesToolNameRestorer returns the request-scoped restorer carried by the
// relay info, or nil when this request never normalized any tool name.
func responsesToolNameRestorer(info *relaycommon.RelayInfo) *relaycommon.ResponsesToolNameRestorer {
	if info == nil {
		return nil
	}
	return info.ResponsesToolNameRestorer
}

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return nil, newResponsesReadResponseBodyError(err)
	}
	if newAPIError := responsesSSETerminalError(c, responseBody, resp.StatusCode); newAPIError != nil {
		return nil, newAPIError
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); responsesOpenAIErrorHasContent(oaiError) {
		common.SetContextKey(c, constant.ContextKeyResponsesErrorEvent, "json")
		return nil, types.WithOpenAIError(*oaiError, responsesOpenAIErrorStatus(resp.StatusCode, oaiError))
	}
	if isRemoteResponsesCompactionRequest(info) {
		if err := validateRemoteResponsesCompactionResponse(&responsesResponse); err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		if err := validateRemoteResponsesCompactionOutput(responsesResponse.Output); err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
	}

	if info != nil && info.ChannelMeta != nil && !common.GetContextKeyBool(c, constant.ContextKeyResponsesEncryptedContextRetry) {
		service.RecordResponsesEncryptedContentAffinityWithStatus(c, responseBody, info.ChannelMeta.ChannelId, resp.StatusCode)
	}

	if responsesResponse.HasImageGenerationCall() {
		c.Set("image_generation_call", true)
		c.Set("image_generation_call_quality", responsesResponse.GetQuality())
		c.Set("image_generation_call_size", responsesResponse.GetSize())
	}
	if responsesResponse.HasCompactionOutput() {
		common.SetContextKey(c, constant.ContextKeyResponsesCompactionOutput, true)
	}

	// 写入新的 response body。上游 echo 回归一化的工具别名，这里在转发前
	// 用请求侧的 restorer 把它们换回客户端原始名；无别名时逐字节原样转发。
	if restorer := responsesToolNameRestorer(info); restorer != nil {
		if restored, changed := restorer.RestoreRawJSON(responseBody); changed {
			responseBody = restored
		}
	}
	// 补齐上游省略的 usage token-detail 对象。只改转发给客户端的字节，不回写
	// responsesResponse：重解码会让插入的零值对象遮蔽上游自己的 fallback 字段，
	// 把按 completion_tokens_details 计的用量清零。带 future 标记的 opaque
	// 负载承诺逐字节保留，不参与改写。
	if !isOpaqueFutureEventData(string(responseBody)) {
		if filled, changed := ensureResponsesUsageDetailObjects(responseBody); changed {
			responseBody = filled
		}
	}
	service.IOCopyBytesGracefully(c, resp, responseBody)

	// compute usage
	usage := dto.Usage{}
	if responsesResponse.Usage != nil {
		applyResponsesUsageDetails(&usage, responsesResponse.Usage, true)
	}
	if info == nil {
		return &usage, nil
	}
	recordResponsesBuiltInToolUsage(c, info, &responsesResponse, responsesOutputToolCallCounts{})
	return &usage, nil
}

func applyResponsesUsageDetails(target *dto.Usage, source *dto.Usage, overwriteZero bool) {
	if target == nil || source == nil {
		return
	}
	if overwriteZero || source.InputTokens != 0 {
		target.PromptTokens = source.InputTokens
	}
	if overwriteZero || source.OutputTokens != 0 {
		target.CompletionTokens = source.OutputTokens
	}
	if overwriteZero || source.TotalTokens != 0 {
		target.TotalTokens = source.TotalTokens
	}
	if source.InputTokensDetails != nil {
		target.PromptTokensDetails.CachedTokens = source.InputTokensDetails.CachedTokens
		target.PromptTokensDetails.ImageTokens = source.InputTokensDetails.ImageTokens
		target.PromptTokensDetails.AudioTokens = source.InputTokensDetails.AudioTokens
	}
	outputDetails, hasOutputDetails := responsesUsageOutputDetails(source, overwriteZero)
	if !hasOutputDetails {
		return
	}
	if overwriteZero || outputDetails.ReasoningTokens != 0 {
		target.CompletionTokenDetails.ReasoningTokens = outputDetails.ReasoningTokens
	}
	if overwriteZero || outputDetails.ImageTokens != 0 {
		target.CompletionTokenDetails.ImageTokens = outputDetails.ImageTokens
	}
	if overwriteZero || outputDetails.AudioTokens != 0 {
		target.CompletionTokenDetails.AudioTokens = outputDetails.AudioTokens
	}
}

func responsesUsageOutputDetails(source *dto.Usage, overwriteZero bool) (dto.OutputTokenDetails, bool) {
	if source == nil {
		return dto.OutputTokenDetails{}, false
	}
	if source.OutputTokensDetails != nil {
		return *source.OutputTokensDetails, true
	}
	details := source.CompletionTokenDetails
	if overwriteZero || details.ReasoningTokens != 0 || details.ImageTokens != 0 || details.AudioTokens != 0 {
		return details, true
	}
	return dto.OutputTokenDetails{}, false
}

func countResponsesOutputToolCalls(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse, skipCounts responsesOutputToolCallCounts) responsesOutputToolCallCounts {
	var counts responsesOutputToolCallCounts
	if response == nil {
		return counts
	}
	for _, output := range response.Output {
		switch output.Type {
		case dto.ResponsesOutputTypeImageGenerationCall:
			spec := imageGenerationCallSpecFromOutput(&output)
			if observedSpec, ok := consumeResponsesImageGenerationCall(c, responsesObservedImageGenerationCallsKey, spec); ok {
				if reconcileImageGenerationCallSpec(info, observedSpec, spec) {
					refreshResponsesImageGenerationCallContext(c, observedSpec, spec)
				}
				counts.imageGeneration++
				counts.imageCalls = append(counts.imageCalls, completedImageGenerationCallSpec(spec, observedSpec))
				continue
			}
			effectiveSpec, ok := countResponsesBuiltInToolCallWithSpec(info, dto.BuildInToolImageGeneration, map[string]any{
				"id":      output.ID,
				"quality": output.Quality,
				"size":    output.Size,
			})
			if ok {
				counts.imageGeneration++
				counts.imageCalls = append(counts.imageCalls, effectiveSpec)
			}
		case dto.BuildInCallWebSearchCall:
			counts.webSearch++
			if skipCounts.webSearch > 0 {
				skipCounts.webSearch--
				continue
			}
			countResponsesBuiltInToolCall(info, dto.BuildInToolWebSearchPreview, nil)
		case dto.BuildInCallFileSearchCall:
			counts.fileSearch++
			if skipCounts.fileSearch > 0 {
				skipCounts.fileSearch--
				continue
			}
			countResponsesBuiltInToolCall(info, dto.BuildInToolFileSearch, nil)
		}
	}
	return counts
}

func countResponsesOutputItemDone(c *gin.Context, info *relaycommon.RelayInfo, item *dto.ResponsesOutput) {
	if item == nil {
		return
	}
	observeResponsesToolCapabilityOutput(c, item)
	switch item.Type {
	case dto.ResponsesOutputTypeImageGenerationCall:
		spec := imageGenerationCallSpecFromOutput(item)
		if completedSpec, ok := consumeResponsesImageGenerationCall(c, responsesCompletedImageGenerationCallsKey, spec); ok {
			if reconcileImageGenerationCallSpec(info, completedSpec, spec) {
				refreshResponsesImageGenerationCallContext(c, completedSpec, spec)
			}
			return
		}
		if c.GetBool(responsesCompletedOutputFinalizedKey) {
			return
		}
		if hasResponsesImageGenerationCallID(c, responsesObservedImageGenerationCallsKey, spec.ID) {
			return
		}
		effectiveSpec, ok := countResponsesBuiltInToolCallWithSpec(info, dto.BuildInToolImageGeneration, map[string]any{
			"id":      item.ID,
			"quality": item.Quality,
			"size":    item.Size,
		})
		if ok {
			addResponsesImageGenerationCall(c, responsesObservedImageGenerationCallsKey, effectiveSpec)
		}
		markResponsesOutputToolCallContext(c, item.Type, item.Quality, item.Size)
	case dto.BuildInCallWebSearchCall:
		if consumeResponsesCompletedToolCallCount(c, responsesCompletedWebSearchCallCountKey) {
			return
		}
		if c.GetBool(responsesCompletedOutputFinalizedKey) {
			return
		}
		if markResponsesObservedToolCallID(c, responsesObservedWebSearchCallIDsKey, strings.TrimSpace(item.ID)) {
			return
		}
		countResponsesBuiltInToolCall(info, dto.BuildInToolWebSearchPreview, nil)
		addResponsesToolCallCount(c, responsesObservedWebSearchCallCountKey, 1)
		markResponsesOutputToolCallContext(c, item.Type, "", "")
	case dto.BuildInCallFileSearchCall:
		if consumeResponsesCompletedToolCallCount(c, responsesCompletedFileSearchCallCountKey) {
			return
		}
		if c.GetBool(responsesCompletedOutputFinalizedKey) {
			return
		}
		if markResponsesObservedToolCallID(c, responsesObservedFileSearchCallIDsKey, strings.TrimSpace(item.ID)) {
			return
		}
		countResponsesBuiltInToolCall(info, dto.BuildInToolFileSearch, nil)
		addResponsesToolCallCount(c, responsesObservedFileSearchCallCountKey, 1)
		markResponsesOutputToolCallContext(c, item.Type, "", "")
	}
}

type pendingResponsesStreamEvent struct {
	response dto.ResponsesStreamResponse
	data     string
}

type remoteCompactionStreamState struct {
	events      []pendingResponsesStreamEvent
	outputItems []dto.ResponsesOutput
	bytes       int
	completed   bool
}

func (s *remoteCompactionStreamState) observe(response dto.ResponsesStreamResponse, completedOutputPresent bool) {
	if response.Type == dto.ResponsesOutputTypeItemDone && response.Item != nil {
		s.outputItems = append(s.outputItems, *response.Item)
	}
	if response.Type == "response.completed" && response.Response != nil {
		s.completed = true
		s.outputItems = mergeRemoteCompactionOutput(s.outputItems, response.Response.Output, completedOutputPresent)
	}
}

func mergeRemoteCompactionOutput(observed, completed []dto.ResponsesOutput, completedOutputPresent bool) []dto.ResponsesOutput {
	if !completedOutputPresent {
		return append([]dto.ResponsesOutput(nil), observed...)
	}
	merged := append([]dto.ResponsesOutput(nil), completed...)
	// An explicitly empty completed output is an authoritative provider
	// snapshot. Do not hide that contradiction by resurrecting an item observed
	// earlier in the stream; validation must reject it as missing compaction.
	if len(completed) == 0 {
		return merged
	}
	for _, item := range merged {
		if isResponsesCompactionOutputType(item.Type) {
			return merged
		}
	}
	for _, item := range observed {
		if isResponsesCompactionOutputType(item.Type) {
			merged = append(merged, item)
		}
	}
	return merged
}

func (s *remoteCompactionStreamState) appendEvent(response dto.ResponsesStreamResponse, data string) error {
	s.bytes += len(data)
	if s.bytes > maxRemoteCompactionStreamBytes {
		return fmt.Errorf("remote compaction stream exceeded %d bytes before validation", maxRemoteCompactionStreamBytes)
	}
	s.events = append(s.events, pendingResponsesStreamEvent{response: response, data: data})
	return nil
}

const maxPendingResponsesStreamPreludeEvents = 8

var responsesOutputItemAddedPreludeEventFields = map[string]struct{}{
	"type":            {},
	"sequence_number": {},
	"output_index":    {},
	"item":            {},
}

var responsesOutputItemAddedPreludeItemFields = map[string]struct{}{
	"id":                {},
	"type":              {},
	"status":            {},
	"role":              {},
	"call_id":           {},
	"name":              {},
	"namespace":         {},
	"execution":         {},
	"content":           {},
	"summary":           {},
	"arguments":         {},
	"input":             {},
	"encrypted_content": {},
}

func isResponsesStreamPreludeEvent(streamResponse dto.ResponsesStreamResponse, data string) bool {
	switch streamResponse.Type {
	case "response.created",
		"response.in_progress",
		"response.queued",
		"codex.rate_limits",
		"codex.response.metadata":
		return true
	}
	return isEmptyResponsesOutputItemAddedPrelude(streamResponse, data)
}

// Output-item added events only describe an in-progress placeholder until they
// carry content, arguments, input, or encrypted state. Buffering that shape
// preserves the retry window without replaying a semantic model event. Unknown
// JSON fields are treated as semantic until the protocol shape is understood.
func isEmptyResponsesOutputItemAddedPrelude(streamResponse dto.ResponsesStreamResponse, data string) bool {
	if streamResponse.Type != dto.ResponsesOutputTypeItemAdded || streamResponse.Item == nil {
		return false
	}
	item := streamResponse.Item
	if strings.TrimSpace(item.Type) == "" || !strings.EqualFold(strings.TrimSpace(item.Status), "in_progress") {
		return false
	}
	if len(item.Content) != 0 ||
		len(item.Summary) != 0 ||
		!isEmptyResponsesPreludeRawValue(item.Arguments) ||
		item.Input != "" ||
		!isEmptyResponsesPreludeRawValue(item.EncryptedContent) {
		return false
	}
	return hasOnlyResponsesOutputItemAddedPreludeFields(data)
}

func isEmptyResponsesPreludeRawValue(value common.RawMessage) bool {
	return common.JsonRawMessageToString(value) == ""
}

func hasOnlyResponsesOutputItemAddedPreludeFields(data string) bool {
	var event map[string]common.RawMessage
	if err := common.UnmarshalJsonStr(data, &event); err != nil {
		return false
	}
	for field := range event {
		if _, ok := responsesOutputItemAddedPreludeEventFields[field]; !ok {
			return false
		}
	}
	rawItem, ok := event["item"]
	if !ok {
		return false
	}
	var item map[string]common.RawMessage
	if err := common.Unmarshal(rawItem, &item); err != nil {
		return false
	}
	for field := range item {
		if _, ok := responsesOutputItemAddedPreludeItemFields[field]; !ok {
			return false
		}
	}
	return true
}

func flushResponsesStreamPrelude(c *gin.Context, info *relaycommon.RelayInfo, pending *[]pendingResponsesStreamEvent) {
	for _, event := range *pending {
		sendResponsesStreamData(c, info, event.response, event.data)
	}
	*pending = nil
}

func markResponsesStreamFirstCommittedEvent(c *gin.Context, eventType string) {
	if c == nil || strings.TrimSpace(eventType) == "" ||
		common.GetContextKeyString(c, constant.ContextKeyResponsesStreamFirstCommittedEvent) != "" {
		return
	}
	common.SetContextKey(c, constant.ContextKeyResponsesStreamFirstCommittedEvent, eventType)
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)
	common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, true)
	common.SetContextKey(c, constant.ContextKeyResponsesStreamFirstCommittedEvent, "")

	var usage = &dto.Usage{}
	var responseTextBuilder strings.Builder
	var fallbackTextTruncated bool
	hasCompletedUsage := false
	pendingPrelude := make([]pendingResponsesStreamEvent, 0, 3)
	remoteCompaction := isRemoteResponsesCompactionRequest(info)
	firstDataEventTimeout := remoteCompactionFirstDataEventTimeout(c, info)
	remoteState := remoteCompactionStreamState{}
	var streamFatalError *types.NewAPIError

	helper.StreamScannerHandlerWithOptions(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		var streamResponse dto.ResponsesStreamResponse
		if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
			logger.LogError(c, "failed to unmarshal stream response: "+err.Error())
			sr.Error(err)
			return
		}
		if info != nil {
			if info.ResponsesStreamObservation != nil {
				info.ResponsesStreamObservation.Observe(streamResponse)
			}
		}
		if remoteCompaction {
			remoteState.observe(streamResponse, responsesStreamCompletedOutputPresent(data))
		}
		switch streamResponse.Type {
		case "response.error", "error", "response.failed":
			common.SetContextKey(c, constant.ContextKeyResponsesErrorEvent, streamResponse.Type)
			openAIError := responsesStreamTerminalOpenAIError(&streamResponse)
			if openAIError == nil {
				err := fmt.Errorf("upstream responses stream returned an invalid error event")
				streamFatalError = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
				sr.Stop(err)
				return
			}
			streamFatalError = types.WithOpenAIError(*openAIError, responsesOpenAIErrorStatus(resp.StatusCode, openAIError))
			sr.Stop(streamFatalError)
			return
		case "response.completed", "response.done", "response.incomplete":
			if streamResponse.Type == "response.incomplete" {
				if streamResponse.Response != nil {
					streamResponse.Response = newIncompleteResponsesTerminalResponse(streamResponse.Response)
				}
			}
			if remoteCompaction {
				if err := validateRemoteResponsesCompactionTerminal(streamResponse.Type, streamResponse.Response); err != nil {
					streamFatalError = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
					sr.Stop(err)
					return
				}
				if err := validateRemoteResponsesCompactionOutput(remoteState.outputItems); err != nil {
					streamFatalError = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
					sr.Stop(err)
					return
				}
			}
			if streamResponse.Response != nil {
				if streamResponse.Response.Usage != nil {
					hasCompletedUsage = true
					applyResponsesUsageDetails(usage, streamResponse.Response.Usage, true)
				}
				recordResponsesBuiltInToolUsage(c, info, streamResponse.Response, observedResponsesOutputToolCallCounts(c))
				if streamResponse.Response.HasImageGenerationCall() {
					if !c.GetBool("image_generation_call") {
						c.Set("image_generation_call", true)
						c.Set("image_generation_call_quality", streamResponse.Response.GetQuality())
						c.Set("image_generation_call_size", streamResponse.Response.GetSize())
					}
				}
				if streamResponse.Response.HasCompactionOutput() {
					common.SetContextKey(c, constant.ContextKeyResponsesCompactionOutput, true)
				}
				if info != nil && info.ChannelMeta != nil && !common.GetContextKeyBool(c, constant.ContextKeyResponsesEncryptedContextRetry) {
					responseBody, err := common.Marshal(streamResponse.Response)
					if err == nil {
						service.RecordResponsesEncryptedContentAffinityWithStatus(c, responseBody, info.ChannelMeta.ChannelId, resp.StatusCode)
					}
				}
			}
			if remoteCompaction {
				common.SetContextKey(c, constant.ContextKeyResponsesCompactionOutput, true)
			}
			sr.Done()
		case "response.output_text.delta":
			// 处理输出文本
			if appendResponsesFallbackText(&responseTextBuilder, streamResponse.Delta) {
				fallbackTextTruncated = true
			}
		case "response.reasoning_summary_text.delta":
			if appendResponsesFallbackText(&responseTextBuilder, streamResponse.Delta) {
				fallbackTextTruncated = true
			}
		case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
			// 工具参数也是模型生成的输出 token。上游完成时不带 usage、本 turn
			// 又只有工具调用（没有正文）时，回退估算的文本为空，usage 会全是 0，
			// 结算按 0 额度把预扣全额退回。把参数增量一并计入估算语料。
			if appendResponsesFallbackText(&responseTextBuilder, streamResponse.Delta) {
				fallbackTextTruncated = true
			}
		case dto.ResponsesOutputTypeItemDone:
			if remoteCompaction {
				// Remote compaction buffers all externally visible effects until the
				// completed response and opaque output have both been validated.
				break
			}
			// 函数调用处理
			if streamResponse.Item != nil {
				if !markResponsesCompactionOutputContext(c, streamResponse.Item) {
					countResponsesOutputItemDone(c, info, streamResponse.Item)
				}
			}
		}
		if remoteCompaction {
			if err := remoteState.appendEvent(streamResponse, data); err != nil {
				streamFatalError = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
				sr.Stop(err)
				return
			}
			if streamResponse.Type == "response.completed" {
				for _, event := range remoteState.events {
					sendResponsesStreamData(c, info, event.response, event.data)
				}
			}
			return
		}
		if isResponsesStreamPreludeEvent(streamResponse, data) {
			if len(pendingPrelude) >= maxPendingResponsesStreamPreludeEvents {
				markResponsesStreamFirstCommittedEvent(c, streamResponse.Type)
				flushResponsesStreamPrelude(c, info, &pendingPrelude)
				sendResponsesStreamData(c, info, streamResponse, data)
				return
			}
			pendingPrelude = append(pendingPrelude, pendingResponsesStreamEvent{response: streamResponse, data: data})
			return
		}
		markResponsesStreamFirstCommittedEvent(c, streamResponse.Type)
		flushResponsesStreamPrelude(c, info, &pendingPrelude)
		sendResponsesStreamData(c, info, streamResponse, data)
	}, helper.StreamScannerOptions{FirstDataEventTimeout: firstDataEventTimeout})
	if remoteCompaction && info != nil && info.StreamStatus != nil &&
		info.StreamStatus.EndReason == relaycommon.StreamEndReasonFirstDataTimeout &&
		info.ReceivedResponseCount == 0 {
		common.SetContextKey(c, constant.ContextKeyResponsesRemoteCompactFirstDataTimeout, true)
		err := fmt.Errorf("remote responses compaction did not receive an upstream data event before configured timeout")
		return nil, types.NewOpenAIError(err, types.ErrorCodeUpstreamTransportInterrupted, http.StatusBadGateway)
	}
	remoteCompactionEndReason := relaycommon.StreamEndReasonNone
	if info != nil && info.StreamStatus != nil {
		remoteCompactionEndReason = info.StreamStatus.EndReason
	}
	if remoteCompaction && !remoteState.completed && streamFatalError == nil &&
		remoteCompactionEndReason != relaycommon.StreamEndReasonClientGone &&
		remoteCompactionEndReason != relaycommon.StreamEndReasonUpstreamInterrupted {
		err := fmt.Errorf("upstream responses stream ended before response.completed")
		streamFatalError = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}
	if streamFatalError != nil {
		return nil, streamFatalError
	}

	if info != nil && info.StreamStatus != nil && info.StreamStatus.EndReason == relaycommon.StreamEndReasonHandlerStop {
		var upstreamErr *types.NewAPIError
		if errors.As(info.StreamStatus.EndError, &upstreamErr) {
			return nil, upstreamErr
		}
		if info.StreamStatus.EndError != nil {
			return nil, types.NewOpenAIError(info.StreamStatus.EndError, types.ErrorCodeBadResponse, http.StatusBadGateway)
		}
	}
	if newAPIError := retryableUpstreamStreamInterruptedError(c, info); newAPIError != nil {
		return nil, newAPIError
	}
	if info != nil && info.StreamStatus != nil &&
		info.StreamStatus.EndReason == relaycommon.StreamEndReasonUpstreamInterrupted {
		err := info.StreamStatus.EndError
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, types.NewOpenAIError(
			err,
			types.ErrorCodeUpstreamTransportInterrupted,
			http.StatusBadGateway,
			types.ErrOptionWithSkipRetry(),
		)
	}

	shouldEstimateCompletionTokens := usage.CompletionTokens == 0 &&
		(!hasCompletedUsage || responseTextBuilder.Len() > 0)
	if shouldEstimateCompletionTokens {
		// 计算输出文本的 token 数量
		tempStr := responseTextBuilder.String()
		if len(tempStr) > 0 {
			// 非正常结束，使用输出文本的 token 数量
			completionTokens := service.CountTextToken(tempStr, info.UpstreamModelName)
			usage.CompletionTokens = completionTokens
			if fallbackTextTruncated {
				logger.LogWarn(c, fmt.Sprintf("responses stream fallback text truncated before token estimation: max_bytes=%d", responsesFallbackTextMaxBytes))
			}
		}
	}

	if usage.PromptTokens == 0 && usage.CompletionTokens != 0 {
		usage.PromptTokens = info.GetEstimatePromptTokens()
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens

	return usage, nil
}

func responsesStreamCompletedOutputPresent(data string) bool {
	var event map[string]common.RawMessage
	if err := common.UnmarshalJsonStr(data, &event); err != nil {
		return false
	}
	responseRaw, ok := event["response"]
	if !ok {
		return false
	}
	var response map[string]common.RawMessage
	if err := common.Unmarshal(responseRaw, &response); err != nil {
		return false
	}
	_, ok = response["output"]
	return ok
}

func responsesStreamOpenAIErrorStatus(openAIError *types.OpenAIError) int {
	return responsesOpenAIErrorStatus(http.StatusOK, openAIError)
}

func newBuiltInToolInfo(toolType string, tool map[string]any) *relaycommon.BuildInToolInfo {
	switch toolType {
	case dto.BuildInToolImageGeneration:
		return &relaycommon.BuildInToolInfo{
			ToolName: toolType,
			Quality:  builtInToolValue(tool, "quality"),
			Size:     builtInToolValue(tool, "size"),
		}
	case dto.BuildInToolWebSearchPreview:
		searchContextSize := builtInToolValue(tool, "search_context_size")
		defaultSearchSize := searchContextSize == ""
		if searchContextSize == "" {
			searchContextSize = "medium"
		}
		return &relaycommon.BuildInToolInfo{
			ToolName:          toolType,
			SearchContextSize: searchContextSize,
			DefaultSearchSize: defaultSearchSize,
		}
	case dto.BuildInToolFileSearch:
		return &relaycommon.BuildInToolInfo{
			ToolName: toolType,
		}
	}
	return nil
}
