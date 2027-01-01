package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
)

const (
	// MaxPixels bounds the pixels of a picture. Phones resize before they send:
	// the server has little memory, and decoding takes what the header says.
	MaxPixels = 4_000_000
	// MaxSide bounds its width and height.
	MaxSide = 2560

	jpegQuality = 85
)

var (
	// ErrInvalidImage says that the bytes are not a whole picture of the type
	// they were sent as.
	ErrInvalidImage = errors.New("media: not a valid picture")
	// ErrImageTooLarge says that the picture has too many pixels.
	ErrImageTooLarge = errors.New("media: the picture is too large")
)

// Reencode returns the picture as a new JPEG. Only the pixels are kept, so
// nothing else that was in the file, such as the place a photo was taken,
// survives. contentType is image/jpeg or image/png.
func Reencode(data []byte, contentType string) ([]byte, error) {
	var config func(io.Reader) (image.Config, error)
	var decode func(io.Reader) (image.Image, error)
	switch contentType {
	case "image/jpeg":
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	case "image/png":
		config, decode = png.DecodeConfig, png.Decode
	default:
		return nil, ErrInvalidImage
	}
	c, err := config(bytes.NewReader(data))
	if err != nil || c.Width < 1 || c.Height < 1 {
		return nil, ErrInvalidImage
	}
	// The sides first, so that the product cannot overflow.
	if c.Width > MaxSide || c.Height > MaxSide || c.Width*c.Height > MaxPixels {
		return nil, ErrImageTooLarge
	}
	switch c.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		// Twice the memory, and no phone makes them.
		return nil, ErrInvalidImage
	}
	picture, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidImage
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("media: encoding: %w", err)
	}
	return out.Bytes(), nil
}
