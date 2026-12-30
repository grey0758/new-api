package relay

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func ImageHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return types.NewErrorWithStatusCode(fmt.Errorf("invalid request type, expected dto.ImageRequest, got %T", info.Request), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(imageReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to ImageRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	if helper.TieredImageRoute(info.OriginModelName) {
		if err := selectTieredImage(info, imageReq, request); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	} else if !helper.TieredImageSite() && info.ChannelId == 8 {
		if upstream, replacement := FlowReplacementImageModel(info.OriginModelName, request); replacement {
			info.UpstreamModelName = upstream
			request.Model = upstream
			normalizeFlowReplacementRequest(request, upstream)
		}
	}
	if price, ok, priceErr := SelectedImagePrice(info.ChannelId, info.OriginModelName, c.GetString("model_mapping"), request); priceErr != nil {
		return types.NewError(priceErr, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	} else if ok {
		info.PriceData.ModelPrice = price
		info.PriceData.UsePrice = true
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	var requestBody io.Reader

	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		requestBody = common.ReaderOnly(storage)
	} else {
		convertedRequest, err := adaptor.ConvertImageRequest(c, info, *request)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed)
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

		switch convertedRequest.(type) {
		case *bytes.Buffer:
			requestBody = convertedRequest.(io.Reader)
		default:
			jsonData, err := common.Marshal(convertedRequest)
			if err != nil {
				return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}

			// apply param override
			if len(info.ParamOverride) > 0 {
				jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
				if err != nil {
					return newAPIErrorFromParamOverride(err)
				}
			}

			if common.DebugEnabled {
				logger.LogDebug(c, fmt.Sprintf("image request body: %s", string(jsonData)))
			}
			requestBody = bytes.NewBuffer(jsonData)
		}
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		options := []types.NewAPIErrorOptions(nil)
		if service.GeneratedAssetsEnabled() {
			options = append(options, types.ErrOptionWithSkipRetry())
		}
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError, options...)
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		info.IsStream = info.IsStream || strings.HasPrefix(httpResp.Header.Get("Content-Type"), "text/event-stream")
		if httpResp.StatusCode != http.StatusOK {
			if httpResp.StatusCode == http.StatusCreated && info.ApiType == constant.APITypeReplicate {
				// replicate channel returns 201 Created when using Prefer: wait, treat it as success.
				httpResp.StatusCode = http.StatusOK
			} else {
				// Only an explicit upstream pre-admission receipt permits a second
				// provider. Timeouts and ambiguous failures can already have created
				// an image and must retain the generated-asset no-retry guard.
				preAdmission := false
				if trustedImageReceipt(c, info, imageReq) {
					body, readErr := io.ReadAll(httpResp.Body)
					_ = httpResp.Body.Close()
					httpResp.Body = io.NopCloser(bytes.NewReader(body))
					if readErr == nil {
						preAdmission = explicitImagePreAdmissionFailure(httpResp.StatusCode, body)
					}
				}
				if info.ApiType == constant.APITypeOpenAI && openai.IsGrsaiImageCompat(info) {
					newAPIError = openai.GrsaiImageErrorHandler(c.Request.Context(), httpResp)
				} else {
					newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
				}
				// reset status code 重置状态码
				service.ResetStatusCode(newAPIError, statusCodeMappingStr)
				if service.GeneratedAssetsEnabled() && !preAdmission {
					newAPIError = types.NewError(newAPIError, newAPIError.GetErrorCode(), types.ErrOptionWithSkipRetry())
				}
				if preAdmission {
					c.Set("image_pre_admission_failure", true)
				}
				return newAPIError
			}
		}
	}

	originalWriter := c.Writer
	var captureWriter *imageResponseCaptureWriter
	if service.GeneratedAssetsEnabled() {
		captureWriter = newImageResponseCaptureWriter(originalWriter)
		c.Writer = captureWriter
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if captureWriter != nil {
		c.Writer = originalWriter
	}
	if newAPIError != nil {
		if captureWriter != nil {
			clearCapturedImageResponseHeaders(originalWriter)
			_ = service.MarkGeneratedImageRequestStorageFailed(
				info.RequestId,
				http.StatusBadGateway,
				"generated_asset_upstream_result_unpersisted",
			)
			return types.NewErrorWithStatusCode(
				fmt.Errorf("generated image upstream result could not be persisted: %w", newAPIError),
				types.ErrorCode("generated_asset_upstream_result_unpersisted"),
				http.StatusBadGateway,
				types.ErrOptionWithSkipRetry(),
			)
		}
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	if captureWriter != nil {
		var imageResponse dto.ImageResponse
		if err := common.Unmarshal(captureWriter.body.Bytes(), &imageResponse); err != nil {
			clearCapturedImageResponseHeaders(originalWriter)
			_ = service.MarkGeneratedImageRequestStorageFailed(
				info.RequestId,
				http.StatusBadGateway,
				"generated_asset_response_parse_failed",
			)
			return types.NewErrorWithStatusCode(
				fmt.Errorf("parse image response for persistence: %w", err),
				types.ErrorCode("generated_asset_response_parse_failed"),
				http.StatusBadGateway,
				types.ErrOptionWithSkipRetry(),
			)
		}
		if err := service.PersistGeneratedImageResponse(c, info, request, &imageResponse); err != nil {
			clearCapturedImageResponseHeaders(originalWriter)
			return types.NewErrorWithStatusCode(
				err,
				types.ErrorCode("generated_asset_persistence_failed"),
				http.StatusServiceUnavailable,
				types.ErrOptionWithSkipRetry(),
			)
		}
		responseBody, err := common.Marshal(imageResponse)
		if err != nil {
			clearCapturedImageResponseHeaders(originalWriter)
			return types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if err := writeCapturedImageResponse(originalWriter, captureWriter.Status(), responseBody); err != nil {
			logger.LogError(c, "generated image was persisted but the response could not be delivered: "+err.Error())
		}
	}

	imageN := uint(1)
	if request.N != nil {
		imageN = *request.N
	}

	// n is handled via OtherRatio so it is applied exactly once in quota
	// calculation (both price-based and ratio-based paths).
	// Adaptors may have already set a more accurate count from the
	// upstream response; only set the default when they haven't.
	if _, hasN := info.PriceData.OtherRatios["n"]; !hasN {
		info.PriceData.AddOtherRatio("n", float64(imageN))
	}

	if usage.(*dto.Usage).TotalTokens == 0 {
		usage.(*dto.Usage).TotalTokens = 1
	}
	if usage.(*dto.Usage).PromptTokens == 0 {
		usage.(*dto.Usage).PromptTokens = 1
	}

	quality := "standard"
	if request.Quality == "hd" {
		quality = "hd"
	}

	var logContent []string

	if len(request.Size) > 0 {
		logContent = append(logContent, fmt.Sprintf("大小 %s", request.Size))
	}
	if len(quality) > 0 {
		logContent = append(logContent, fmt.Sprintf("品质 %s", quality))
	}
	if imageN > 0 {
		logContent = append(logContent, fmt.Sprintf("生成数量 %d", imageN))
	}

	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), logContent)
	return nil
}

// The two trusted image gateways issue this receipt only before creating a
// provider task. A status code, free text, or a missing outcome is insufficient.
func explicitImagePreAdmissionFailure(status int, body []byte) bool {
	if status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
		return false
	}
	var payload struct {
		ExecutionOutcome string `json:"execution_outcome"`
		FailureCode      string `json:"failure_code"`
		Detail           struct {
			ExecutionOutcome string `json:"execution_outcome"`
			FailureCode      string `json:"failure_code"`
		} `json:"detail"`
	}
	if common.Unmarshal(body, &payload) != nil {
		return false
	}
	if payload.ExecutionOutcome != "" && payload.Detail.ExecutionOutcome != "" &&
		(payload.ExecutionOutcome != payload.Detail.ExecutionOutcome || payload.FailureCode != payload.Detail.FailureCode) {
		return false
	}
	if payload.ExecutionOutcome == "not_started" {
		return payload.FailureCode == "image_capacity_exceeded" || payload.FailureCode == "image_account_pool_unavailable" || payload.FailureCode == "account_unavailable"
	}
	return payload.Detail.ExecutionOutcome == "not_started" &&
		(payload.Detail.FailureCode == "image_capacity_exceeded" || payload.Detail.FailureCode == "image_account_pool_unavailable" || payload.Detail.FailureCode == "account_unavailable")
}
