package video

// maxHardwareRetries 限制同一個解碼器重建硬體的次數，避免時好時壞的驅動程式反覆中斷畫面。
const maxHardwareRetries = 3

// hardwareRetry 區分「硬體不支援」與「原本正常的硬體工作階段失效」。
// 後者（例如睡眠喚醒或驅動程式重設）重建即可恢復，不應讓整個連線改用 CPU。
type hardwareRetry struct {
	working bool
	used    int
}

func (h *hardwareRetry) succeeded() { h.working = true }

// failed 回報是否值得重建硬體解碼器；剛重建就失敗時不再嘗試。
func (h *hardwareRetry) failed() bool {
	if !h.working || h.used >= maxHardwareRetries {
		return false
	}
	h.working = false
	h.used++
	return true
}
