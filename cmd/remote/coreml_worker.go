package main

import (
	"image"
	"image/draw"
	"log/slog"
	"sync/atomic"
	"time"
	"yourdesk/internal/superres"
)

var viewerSuperResolution atomic.Int32

// 新影格送出這麼久仍沒有結果，表示推論卡住，改用 FSR 1 顯示最新畫面。
const mlStaleAfter = 2 * time.Second

// 單一背景推論、最多一張待處理影格；不累積延遲，也不在 UI 執行 Core ML。
type mlJob struct {
	model               int
	frame               *image.RGBA
	display, generation int
	sequence            uint64
}
type mlResult struct {
	frame, source                      *image.RGBA // source 是已用完的快照。
	display, generation, width, height int
	sequence                           uint64
	err                                error
}
type mlWorker struct {
	frame                  *image.RGBA
	revision               uint64
	initialized            bool
	jobs                   chan mlJob
	results                chan mlResult
	outputs                chan *image.RGBA // 已不再顯示的放大結果，供下一次推論寫入。
	snapshot               *image.RGBA      // 已用完的快照，供下一張影格重用。
	done                   chan struct{}
	generation             int
	width, height, display int
	reason                 string
	retryAt                time.Time
	sequence, completed    uint64    // 最近送出與已有結果的工作；不同代表仍在推論。
	waiting                time.Time // 尚無結果的影格從何時開始等待。
}

func newMLWorker() *mlWorker {
	w := &mlWorker{jobs: make(chan mlJob, 1), results: make(chan mlResult, 1), outputs: make(chan *image.RGBA, 1), done: make(chan struct{})}
	go func() {
		for {
			select {
			case <-w.done:
				return
			case job := <-w.jobs:
				var reuse *image.RGBA
				select {
				case reuse = <-w.outputs:
				default:
				}
				result, err := superres.Enhance(job.model, job.frame, reuse)
				r := mlResult{result, job.frame, job.display, job.generation, job.frame.Bounds().Dx(), job.frame.Bounds().Dy(), job.sequence, err}
				select {
				case <-w.results:
				default:
				}
				select {
				case w.results <- r:
				case <-w.done:
					return
				}
			}
		}
	}()
	return w
}
func (w *mlWorker) reset() {
	w.generation++
	w.initialized = false
	w.completed, w.waiting = w.sequence, time.Time{}
	w.frame, w.snapshot = nil, nil
	select {
	case <-w.jobs:
	default:
	}
	select {
	case <-w.outputs:
	default:
	}
	w.reason = ""
	w.retryAt = time.Time{}
}
func (w *mlWorker) Close() { close(w.done); w.reset() }
func (w *mlWorker) submit(frame *image.RGBA, display, model int) {
	if w.width != frame.Bounds().Dx() || w.height != frame.Bounds().Dy() || w.display != display {
		w.reset()
		w.width, w.height, w.display = frame.Bounds().Dx(), frame.Bounds().Dy(), display
	}
	superres.Prepare(model)
	if !superres.Ready(model) || time.Now().Before(w.retryAt) {
		return
	}
	w.initialized = true
	w.enqueue(frame, display, model)
}

func (w *mlWorker) enqueue(frame *image.RGBA, display, model int) {
	// 以最新快照替換尚未開始的工作。
	// 只重用從佇列取回或 worker 已交還的快照；worker 處理中的影格仍保有獨立像素。
	var snapshot *image.RGBA
	select {
	case pending := <-w.jobs:
		snapshot = pending.frame
	default:
		snapshot, w.snapshot = w.snapshot, nil
	}
	bounds := image.Rect(0, 0, frame.Bounds().Dx(), frame.Bounds().Dy())
	if snapshot == nil || snapshot == frame || snapshot.Bounds() != bounds || snapshot.Stride != bounds.Dx()*4 || len(snapshot.Pix) != bounds.Dx()*bounds.Dy()*4 {
		snapshot = image.NewRGBA(bounds)
	}
	draw.Draw(snapshot, bounds, frame, frame.Bounds().Min, draw.Src)
	w.sequence++
	if w.waiting.IsZero() {
		w.waiting = time.Now()
	}
	select {
	case w.jobs <- mlJob{model, snapshot, display, w.generation, w.sequence}:
	default:
	}
}

// busy 回報是否有尚未顯示的結果；等待期間須持續重畫，完成後才不會延遲呈現。
func (w *mlWorker) busy() bool { return w.sequence != w.completed }

// current 接收完成的結果，並回報 w.frame 是否可供顯示。
// 不保留世代不符的結果：關閉或切換尺寸後，舊影格應立即釋放。
func (w *mlWorker) current() bool {
	select {
	case result := <-w.results:
		if result.generation == w.generation && result.display == w.display && result.width == w.width && result.height == w.height {
			w.snapshot, w.completed, w.waiting = result.source, result.sequence, time.Time{}
			if w.busy() {
				w.waiting = time.Now()
			}
			if result.err != nil {
				slog.Warn("Core ML 超解析度回退", "error", result.err)
				w.generation++
				select {
				case <-w.jobs:
				default:
				}
				w.completed, w.waiting = w.sequence, time.Time{}
				w.reason = "Core ML 推論失敗，回退 FSR 1"
				w.retryAt = time.Now().Add(10 * time.Second)
				w.frame = nil
			} else {
				if w.frame != nil {
					select {
					case w.outputs <- w.frame:
					default:
					}
				}
				w.frame = result.frame
				w.revision++
				w.reason = ""
			}
		}
	default:
	}
	// 沒有新影格時結果仍對應目前畫面，不會過期。
	return w.frame != nil && (w.waiting.IsZero() || time.Since(w.waiting) <= mlStaleAfter)
}
