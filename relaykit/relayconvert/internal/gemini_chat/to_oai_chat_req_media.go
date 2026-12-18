package geminichat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

func geminiFunctionArgumentsJSON(arguments any) (string, error) {
	if arguments == nil {
		return "{}", nil
	}
	var data []byte
	switch value := arguments.(type) {
	case string:
		data = []byte(strings.TrimSpace(value))
	case json.RawMessage:
		data = value
	case []byte:
		data = value
	default:
		var err error
		data, err = kitutil.Marshal(value)
		if err != nil {
			return "", err
		}
	}
	if len(data) == 0 || strings.TrimSpace(string(data)) == "null" {
		return "{}", nil
	}
	var object map[string]any
	if err := kitutil.Unmarshal(data, &object); err != nil || object == nil {
		return "", fmt.Errorf("gemini functionCall arguments must be a JSON object")
	}
	return string(data), nil
}

func geminiInlineDataToChatMedia(data *dto.GeminiInlineData) dto.MediaContent {
	mimeType := strings.ToLower(strings.TrimSpace(data.MimeType))
	dataURL := fmt.Sprintf("data:%s;base64,%s", data.MimeType, data.Data)
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return dto.MediaContent{Type: dto.ContentTypeImageURL, ImageUrl: &dto.MessageImageUrl{Url: dataURL, Detail: "auto", MimeType: data.MimeType}}
	case strings.HasPrefix(mimeType, "audio/"):
		return dto.MediaContent{Type: dto.ContentTypeInputAudio, InputAudio: &dto.MessageInputAudio{Data: data.Data, Format: strings.TrimPrefix(mimeType, "audio/")}}
	case strings.HasPrefix(mimeType, "video/"):
		return dto.MediaContent{Type: dto.ContentTypeVideoUrl, VideoUrl: &dto.MessageVideoUrl{Url: dataURL}}
	default:
		return dto.MediaContent{Type: dto.ContentTypeFile, File: &dto.MessageFile{FileData: data.Data, MimeType: data.MimeType}}
	}
}

func geminiFileDataToChatMedia(data *dto.GeminiFileData) dto.MediaContent {
	mimeType := strings.ToLower(strings.TrimSpace(data.MimeType))
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return dto.MediaContent{Type: dto.ContentTypeImageURL, ImageUrl: &dto.MessageImageUrl{Url: data.FileUri, Detail: "auto", MimeType: data.MimeType}}
	case strings.HasPrefix(mimeType, "video/"):
		return dto.MediaContent{Type: dto.ContentTypeVideoUrl, VideoUrl: &dto.MessageVideoUrl{Url: data.FileUri}}
	default:
		return dto.MediaContent{Type: dto.ContentTypeFile, File: &dto.MessageFile{FileUrl: data.FileUri, MimeType: data.MimeType}}
	}
}
