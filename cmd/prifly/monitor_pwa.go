package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"sync"

	"github.com/stenhigh/prifly/assets"
)

//go:embed monitor-personal.js monitor-personal.css monitor-worker.js monitor.webmanifest
var personalAssets embed.FS

func monitorPersonalAssets(mux *http.ServeMux) {
	for name, media := range map[string]string{"monitor-personal.js": "text/javascript; charset=utf-8", "monitor-worker.js": "text/javascript; charset=utf-8", "monitor-personal.css": "text/css; charset=utf-8", "monitor.webmanifest": "application/manifest+json"} {
		body, _ := personalAssets.ReadFile(name)
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", media)
			_, _ = w.Write(body)
		})
	}
	for _, size := range []int{192, 512} {
		makeIcon := sync.OnceValue(func() []byte {
			src, err := jpeg.Decode(bytes.NewReader(assets.MonitorLogo))
			if err != nil {
				return nil
			}
			bounds := src.Bounds()
			side := min(bounds.Dx(), bounds.Dy())
			ox := bounds.Min.X + (bounds.Dx()-side)/2
			oy := bounds.Min.Y + (bounds.Dy()-side)/2
			dst := image.NewRGBA(image.Rect(0, 0, size, size))
			for y := range size {
				for x := range size {
					dst.Set(x, y, src.At(ox+x*side/size, oy+y*side/size))
				}
			}
			var out bytes.Buffer
			if png.Encode(&out, dst) != nil {
				return nil
			}
			return out.Bytes()
		})
		mux.HandleFunc(fmt.Sprintf("/monitor-icon-%d.png", size), func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(makeIcon())
		})
	}
}
