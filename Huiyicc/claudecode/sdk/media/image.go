// Package media validates and prepares user attachments and Read tool media.
package media

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"

	"github.com/Huiyicc/claudecode/sdk/message"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const MaxFileBytes = 20 << 20

func Block(kind, mime string, raw []byte) message.ContentBlock {
	block := message.ContentBlock{Type: kind}
	block.SetAdditional("source", map[string]any{"type": "base64", "media_type": mime, "data": base64.StdEncoding.EncodeToString(raw)})
	return block
}

func Image(raw []byte) (message.ContentBlock, string, error) {
	if len(raw) > MaxFileBytes {
		return message.ContentBlock{}, "", fmt.Errorf("image exceeds 20 MiB input limit")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return message.ContentBlock{}, "", fmt.Errorf("invalid image: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 32_000_000 {
		return message.ContentBlock{}, "", fmt.Errorf("image exceeds 32 million pixels; crop or resize it first")
	}
	mime := "image/" + format
	width, height := config.Width, config.Height
	if width > 1568 || height > 1568 || len(raw) > 5<<20 {
		decoded, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return message.ContentBlock{}, "", err
		}
		if max(width, height) > 1568 {
			scale := 1568.0 / float64(max(width, height))
			width = max(1, int(float64(width)*scale))
			height = max(1, int(float64(height)*scale))
		}
		scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), decoded, decoded.Bounds(), draw.Src, nil)
		var output bytes.Buffer
		if format == "jpeg" {
			err = jpeg.Encode(&output, scaled, &jpeg.Options{Quality: 85})
			mime = "image/jpeg"
		} else {
			err = png.Encode(&output, scaled)
			mime = "image/png"
		}
		if err != nil {
			return message.ContentBlock{}, "", err
		}
		raw = output.Bytes()
	}
	if len(raw) > 5<<20 {
		return message.ContentBlock{}, "", fmt.Errorf("encoded image exceeds 5 MiB; crop it first")
	}
	metadata := fmt.Sprintf("Image: original %dx%d pixels; displayed %dx%d pixels.", config.Width, config.Height, width, height)
	return Block(message.BlockImage, mime, raw), metadata, nil
}
