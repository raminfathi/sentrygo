package vision

import (
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"log"
	"os"

	pigo "github.com/esimov/pigo/core"
)

type FaceDetector struct {
	classifier *pigo.Pigo
}

func NewFaceDetector(cascadePath string) (*FaceDetector, error) {
	cascadeFile, err := os.ReadFile(cascadePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read cascade file: %w", err)
	}

	p := pigo.NewPigo()
	classifier, err := p.Unpack(cascadeFile)
	if err != nil {
		return nil, fmt.Errorf("failed to unpack cascade: %w", err)
	}

	log.Println("AI Vision Module: Pigo Face Detector initialized successfully.")
	return &FaceDetector{classifier: classifier}, nil
}

// ContainsFace scans an image (downscaled for speed) and returns true if at least one face is detected.
func (fd *FaceDetector) ContainsFace(imagePath string) bool {
	file, err := os.Open(imagePath)
	if err != nil {
		log.Printf("Vision Error: Cannot open image %s: %v", imagePath, err)
		return false
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	if err != nil {
		log.Printf("Vision Error: Cannot decode image %s: %v", imagePath, err)
		return false
	}

	// Downscale large camera snapshots (e.g. 1920x1080) to max width 640px for fast detection
	resized := downscaleImage(img, 640)

	pixels := pigo.RgbToGrayscale(resized)
	cols, rows := resized.Bounds().Dx(), resized.Bounds().Dy()

	cParams := pigo.CascadeParams{
		MinSize:     24,
		MaxSize:     400,
		ShiftFactor: 0.1,
		ScaleFactor: 1.1,
		ImageParams: pigo.ImageParams{
			Pixels: pixels,
			Rows:   rows,
			Cols:   cols,
			Dim:    cols,
		},
	}

	dets := fd.classifier.RunCascade(cParams, 0.0)
	dets = fd.classifier.ClusterDetections(dets, 0.2)

	return len(dets) > 0
}

func downscaleImage(src image.Image, maxWidth int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxWidth || w == 0 || h == 0 {
		return src
	}

	newW := maxWidth
	newH := (h * maxWidth) / w
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))

	for y := 0; y < newH; y++ {
		srcY := b.Min.Y + (y*h)/newH
		for x := 0; x < newW; x++ {
			srcX := b.Min.X + (x*w)/newW
			dst.Set(x, y, color.RGBAModel.Convert(src.At(srcX, srcY)))
		}
	}
	return dst
}
