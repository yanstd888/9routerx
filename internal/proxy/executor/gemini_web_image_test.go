package executor

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"
)

// geminiWebImageMessage is one user message carrying a single image part.
func geminiWebImageMessage(t *testing.T, url string) deepSeekMessage {
	t.Helper()
	return deepSeekMessage{Role: "user", Content: jsontext.Value(
		fmt.Sprintf(`[{"type":"image_url","image_url":{"url":%q}}]`, url))}
}

// geminiWebDataURL is a data URL whose decoded payload is size bytes.
func geminiWebDataURL(size int) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, size))
}

func TestGeminiWebCollectImagesRejectsTooManyImages(t *testing.T) {
	var messages []deepSeekMessage
	for i := 0; i < geminiWebMaxImages+1; i++ {
		messages = append(messages, geminiWebImageMessage(t, geminiWebDataURL(1)))
	}
	images, err := geminiWebCollectImages(context.Background(), messages)
	if err == nil {
		t.Fatalf("collected %d images without an error, want the %d-image cap", len(images), geminiWebMaxImages)
	}
	if !strings.Contains(err.Error(), "images") {
		t.Fatalf("error %q does not report the image cap", err)
	}
}

func TestGeminiWebCollectImagesRejectsTotalBytes(t *testing.T) {
	messages := []deepSeekMessage{
		geminiWebImageMessage(t, geminiWebDataURL(geminiWebMaxImageBytes)),
		geminiWebImageMessage(t, geminiWebDataURL(1)),
	}
	_, err := geminiWebCollectImages(context.Background(), messages)
	if err == nil {
		t.Fatal("collected images past the total byte cap without an error")
	}
	if !strings.Contains(err.Error(), "total") {
		t.Fatalf("error %q does not report the total byte cap", err)
	}
}

func TestGeminiWebCollectImagesAcceptsWithinCaps(t *testing.T) {
	messages := []deepSeekMessage{
		geminiWebImageMessage(t, geminiWebDataURL(8)),
		geminiWebImageMessage(t, geminiWebDataURL(8)),
	}
	images, err := geminiWebCollectImages(context.Background(), messages)
	if err != nil {
		t.Fatalf("collect images: %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("collected %d images, want 2", len(images))
	}
}

func TestGeminiWebMultipartBodySanitizesHeaders(t *testing.T) {
	body := geminiWebMultipartBody("BOUNDARY", geminiWebImage{
		Data: []byte("x"),
		MIME: "image/png\r\nX-Injected: 1",
		Name: `a\`,
	})
	if strings.Contains(body, "\r\nX-Injected") {
		t.Fatalf("multipart body carries an injected header: %q", body)
	}
	if !strings.Contains(body, "filename=\"a_\"") {
		t.Fatalf("multipart filename is not escaped safely: %q", body)
	}
	if !strings.Contains(body, "Content-Type: image/png\r\n") {
		t.Fatalf("multipart content type is not sanitized: %q", body)
	}
}
