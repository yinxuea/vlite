// 加载辅助：把文件解码成开窗状态与取色像素存储。
package domain

// WindowLoad 是一次开窗所需的状态与取色存储。
type WindowLoad struct {
	State ViewState
	Store *RGBAStore
}

// LoadForWindow 从文件解码出开窗状态（fit 居中）与取色像素。
// 取色像素另存失败不致命：仍返回有效 State，Store 为 nil。
func LoadForWindow(path string, viewW, viewH float64) (WindowLoad, error) {
	store, err := LoadRGBA(path)
	if err != nil {
		return WindowLoad{}, err
	}
	b := store.img.Bounds()
	v := ViewState{ImgW: float64(b.Dx()), ImgH: float64(b.Dy()), ViewW: viewW, ViewH: viewH}
	v.Fit()
	return WindowLoad{State: v, Store: store}, nil
}
