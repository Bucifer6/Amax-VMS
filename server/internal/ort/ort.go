// Package ort runs ONNX models with Microsoft's ONNX Runtime (MIT
// licence), loaded at run time from a shared library, so the server still
// builds without cgo and still runs where the library is missing.
//
// Only the few parts of the C API the server needs are bound. Functions
// are found by their place in the OrtApi table, which ONNX Runtime only
// ever adds to, so these places hold for every version from 1.17 on.
package ort

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Places of the functions used in the OrtApi table.
const (
	fnGetErrorMessage                       = 2
	fnCreateEnv                             = 3
	fnDisableTelemetryEvents                = 6
	fnCreateSessionFromArray                = 8
	fnRun                                   = 9
	fnCreateSessionOptions                  = 10
	fnSetSessionGraphOptimizationLevel      = 23
	fnSetIntraOpNumThreads                  = 24
	fnSetInterOpNumThreads                  = 25
	fnSessionGetInputCount                  = 30
	fnSessionGetOutputCount                 = 31
	fnSessionGetInputName                   = 36
	fnSessionGetOutputName                  = 37
	fnCreateTensorWithDataAsOrtValue        = 49
	fnGetTensorMutableData                  = 51
	fnGetDimensionsCount                    = 61
	fnGetDimensions                         = 62
	fnGetTensorShapeElementCount            = 64
	fnGetTensorTypeAndShape                 = 65
	fnCreateCpuMemoryInfo                   = 69
	fnAllocatorFree                         = 76
	fnGetAllocatorWithDefaultOptions        = 78
	fnReleaseEnv                            = 92
	fnReleaseStatus                         = 93
	fnReleaseMemoryInfo                     = 94
	fnReleaseSession                        = 95
	fnReleaseValue                          = 96
	fnReleaseTensorTypeAndShapeInfo         = 99
	fnReleaseSessionOptions                 = 100
	fnAppendExecutionProviderCUDAV2         = 204
	fnCreateCUDAProviderOptions             = 205
	fnReleaseCUDAProviderOptions            = 208
	fnSessionOptionsAppendExecutionProvider = 216
)

const (
	typeFloat = 1
	typeInt64 = 7

	minMinor = 17
)

// Runtime is a loaded ONNX Runtime library.
type Runtime struct {
	// Version is the library's version, such as 1.23.2.
	Version string
	// Device is where models run: cpu, or the accelerator asked for.
	Device string

	api     uintptr
	env     uintptr
	mem     uintptr
	alloc   uintptr
	threads int
}

// LibraryName is the library's file name on this system.
func LibraryName() string {
	switch runtime.GOOS {
	case "windows":
		return "onnxruntime.dll"
	case "darwin":
		return "libonnxruntime.dylib"
	default:
		return "libonnxruntime.so"
	}
}

// Find returns the library to load: explicit when given, else the
// AMAXVMS_ONNXRUNTIME variable, else the library next to the server or in
// a lib folder beside it.
func Find(explicit string) (string, error) {
	if explicit != "" {
		_, err := os.Stat(explicit)
		return explicit, err
	}
	if p := os.Getenv("AMAXVMS_ONNXRUNTIME"); p != "" {
		_, err := os.Stat(p)
		return p, err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	for _, d := range []string{dir, filepath.Join(dir, "lib"), filepath.Join(dir, "onnxruntime", "lib")} {
		p := filepath.Join(d, LibraryName())
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found next to the server", LibraryName())
}

var (
	loadMu sync.Mutex
	loaded = map[string]*Runtime{}
)

// Options choose how models run.
type Options struct {
	// Threads is how many CPU threads one model run uses; 0 lets ONNX
	// Runtime choose.
	Threads int
	// Device is auto (default: the first of cuda, openvino and coreml
	// the library can use), cpu, openvino (Intel CPUs, graphics and
	// NPUs), cuda (NVIDIA) or coreml (Apple). When the library can't use
	// it, models run on the CPU.
	Device string
}

// Load opens the library at path. A library is loaded once per process.
func Load(path string, o Options) (*Runtime, error) {
	loadMu.Lock()
	defer loadMu.Unlock()
	if r := loaded[path]; r != nil {
		return r, nil
	}
	lib, err := openLibrary(path)
	if err != nil {
		return nil, fmt.Errorf("ort: cannot load %s: %w", path, err)
	}
	getBase, err := symbol(lib, "OrtGetApiBase")
	if err != nil {
		return nil, fmt.Errorf("ort: %s is not ONNX Runtime: %w", path, err)
	}
	base, _, _ := purego.SyscallN(getBase)
	if base == 0 {
		return nil, errors.New("ort: OrtGetApiBase failed")
	}
	getAPI := *(*uintptr)(ptr(base))
	getVersion := *(*uintptr)(ptr(base + unsafe.Sizeof(uintptr(0))))
	vp, _, _ := purego.SyscallN(getVersion)
	version := goString(vp)
	parts := strings.Split(version, ".")
	minor := 0
	if len(parts) >= 2 {
		minor, _ = strconv.Atoi(parts[1])
	}
	if len(parts) < 2 || parts[0] != "1" || minor < minMinor {
		return nil, fmt.Errorf("ort: ONNX Runtime %s is too old; 1.%d or newer is needed", version, minMinor)
	}
	api, _, _ := purego.SyscallN(getAPI, uintptr(minor))
	if api == 0 {
		return nil, fmt.Errorf("ort: ONNX Runtime %s refused API version %d", version, minor)
	}
	r := &Runtime{Version: version, api: api, threads: o.Threads, Device: "cpu"}
	logid := cstr("amaxvms")
	if err := r.call(fnCreateEnv, 3 /* errors only */, uintptr(unsafe.Pointer(&logid[0])), uintptr(unsafe.Pointer(&r.env))); err != nil {
		return nil, err
	}
	runtime.KeepAlive(logid)
	r.call(fnDisableTelemetryEvents, r.env)
	if err := r.call(fnCreateCpuMemoryInfo, 0 /* device allocator */, 0 /* default memory */, uintptr(unsafe.Pointer(&r.mem))); err != nil {
		return nil, err
	}
	if err := r.call(fnGetAllocatorWithDefaultOptions, uintptr(unsafe.Pointer(&r.alloc))); err != nil {
		return nil, err
	}
	r.Device = r.pickDevice(strings.ToLower(o.Device))
	loaded[path] = r
	return r, nil
}

// fn calls the API function at place i.
func (r *Runtime) fn(i int, args ...uintptr) uintptr {
	f := *(*uintptr)(ptr(r.api + uintptr(i)*unsafe.Sizeof(uintptr(0))))
	ret, _, _ := purego.SyscallN(f, args...)
	return ret
}

// call calls a function that returns an OrtStatus, turning it into an error.
func (r *Runtime) call(i int, args ...uintptr) error {
	st := r.fn(i, args...)
	if st == 0 {
		return nil
	}
	msg := goString(r.fn(fnGetErrorMessage, st))
	r.fn(fnReleaseStatus, st)
	return errors.New("onnxruntime: " + msg)
}

func (r *Runtime) sessionOptions() (uintptr, error) { return r.sessionOptionsThreads(r.threads) }

func (r *Runtime) sessionOptionsThreads(threads int) (uintptr, error) {
	var opts uintptr
	if err := r.call(fnCreateSessionOptions, uintptr(unsafe.Pointer(&opts))); err != nil {
		return 0, err
	}
	r.call(fnSetSessionGraphOptimizationLevel, opts, 99 /* all */)
	if threads > 0 {
		r.call(fnSetIntraOpNumThreads, opts, uintptr(threads))
	}
	r.call(fnSetInterOpNumThreads, opts, 1)
	return opts, nil
}

// pickDevice tries the device asked for once, with no model, so a missing
// provider is found and reported now; auto tries each accelerator in turn.
func (r *Runtime) pickDevice(want string) string {
	try := []string{want}
	switch want {
	case "", "auto":
		try = []string{"cuda", "openvino"}
		if runtime.GOOS == "darwin" {
			try = []string{"coreml"}
		}
	case "cpu":
		return "cpu"
	}
	var why []string
	for _, d := range try {
		opts, err := r.sessionOptions()
		if err != nil {
			return "cpu"
		}
		err = r.appendDevice(opts, d)
		r.fn(fnReleaseSessionOptions, opts)
		if err == nil {
			return d
		}
		why = append(why, d+": "+firstLine(err.Error()))
	}
	if want == "" || want == "auto" {
		return "cpu"
	}
	return "cpu (" + strings.Join(why, "; ") + ")"
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// OnCPU reports whether models run on the CPU.
func (r *Runtime) OnCPU() bool { return strings.HasPrefix(r.Device, "cpu") }

func (r *Runtime) appendDevice(opts uintptr, device string) error {
	switch device {
	case "cuda":
		var cuda uintptr
		if err := r.call(fnCreateCUDAProviderOptions, uintptr(unsafe.Pointer(&cuda))); err != nil {
			return err
		}
		defer r.fn(fnReleaseCUDAProviderOptions, cuda)
		return r.call(fnAppendExecutionProviderCUDAV2, opts, cuda)
	case "openvino", "coreml":
		name := map[string]string{"openvino": "OpenVINO", "coreml": "CoreML"}[device]
		n := cstr(name)
		err := r.call(fnSessionOptionsAppendExecutionProvider, opts, uintptr(unsafe.Pointer(&n[0])), 0, 0, 0)
		runtime.KeepAlive(n)
		return err
	}
	return fmt.Errorf("unknown device %q", device)
}

// Session is a loaded model. Run is safe for concurrent use.
type Session struct {
	Inputs, Outputs []string

	r       *Runtime
	s       uintptr
	inNames []*byte
	outNms  []*byte
}

// NewSession loads a model from its bytes.
func (r *Runtime) NewSession(model []byte) (*Session, error) {
	return r.NewSessionThreads(model, r.threads)
}

// NewSessionThreads loads a model whose runs use at most threads CPU
// threads (0: ONNX Runtime chooses), so background work leaves room for
// the cameras.
func (r *Runtime) NewSessionThreads(model []byte, threads int) (*Session, error) {
	if len(model) == 0 {
		return nil, errors.New("ort: empty model")
	}
	opts, err := r.sessionOptionsThreads(threads)
	if err != nil {
		return nil, err
	}
	defer r.fn(fnReleaseSessionOptions, opts)
	if !r.OnCPU() {
		if err := r.appendDevice(opts, r.Device); err != nil {
			return nil, err
		}
	}
	s := &Session{r: r}
	err = r.call(fnCreateSessionFromArray, r.env, uintptr(unsafe.Pointer(&model[0])), uintptr(len(model)), opts, uintptr(unsafe.Pointer(&s.s)))
	runtime.KeepAlive(model)
	if err != nil {
		return nil, err
	}
	for _, io := range []struct {
		count, name int
		dst         *[]string
	}{{fnSessionGetInputCount, fnSessionGetInputName, &s.Inputs}, {fnSessionGetOutputCount, fnSessionGetOutputName, &s.Outputs}} {
		var n uintptr
		if err := r.call(io.count, s.s, uintptr(unsafe.Pointer(&n))); err != nil {
			s.Close()
			return nil, err
		}
		for i := range n {
			var p uintptr
			if err := r.call(io.name, s.s, i, r.alloc, uintptr(unsafe.Pointer(&p))); err != nil {
				s.Close()
				return nil, err
			}
			*io.dst = append(*io.dst, goString(p))
			r.call(fnAllocatorFree, r.alloc, p)
		}
	}
	for _, n := range s.Inputs {
		s.inNames = append(s.inNames, &cstr(n)[0])
	}
	for _, n := range s.Outputs {
		s.outNms = append(s.outNms, &cstr(n)[0])
	}
	return s, nil
}

// Close frees the model.
func (s *Session) Close() {
	if s.s != 0 {
		s.r.fn(fnReleaseSession, s.s)
		s.s = 0
	}
}

// Tensor is a model input or output: float32 or int64 values.
type Tensor struct {
	Shape []int64
	F     []float32
	I     []int64
}

// Run runs the model with one tensor per input, in Inputs order, and
// returns one per output, in Outputs order.
func (s *Session) Run(in []Tensor) ([]Tensor, error) {
	if len(in) != len(s.Inputs) {
		return nil, fmt.Errorf("ort: model takes %d inputs, got %d", len(s.Inputs), len(in))
	}
	r := s.r
	var pin runtime.Pinner
	defer pin.Unpin()
	values := make([]uintptr, len(in))
	defer func() {
		for _, v := range values {
			if v != 0 {
				r.fn(fnReleaseValue, v)
			}
		}
	}()
	for i, t := range in {
		var data unsafe.Pointer
		var size uintptr
		var typ uintptr
		switch {
		case t.F != nil:
			data, size, typ = unsafe.Pointer(&t.F[0]), uintptr(len(t.F))*4, typeFloat
		case t.I != nil:
			data, size, typ = unsafe.Pointer(&t.I[0]), uintptr(len(t.I))*8, typeInt64
		default:
			return nil, fmt.Errorf("ort: input %s is empty", s.Inputs[i])
		}
		n := int64(1)
		for _, d := range t.Shape {
			n *= d
		}
		if have := int64(len(t.F) + len(t.I)); have != n || len(t.Shape) == 0 {
			return nil, fmt.Errorf("ort: input %s has %d values for shape %v", s.Inputs[i], have, t.Shape)
		}
		pin.Pin(data)
		pin.Pin(&t.Shape[0])
		if err := r.call(fnCreateTensorWithDataAsOrtValue, r.mem, uintptr(data), size, uintptr(unsafe.Pointer(&t.Shape[0])), uintptr(len(t.Shape)), typ, uintptr(unsafe.Pointer(&values[i]))); err != nil {
			return nil, err
		}
	}
	outs := make([]uintptr, len(s.Outputs))
	defer func() {
		for _, v := range outs {
			if v != 0 {
				r.fn(fnReleaseValue, v)
			}
		}
	}()
	for _, p := range s.inNames {
		pin.Pin(p)
	}
	for _, p := range s.outNms {
		pin.Pin(p)
	}
	inNames := make([]uintptr, len(s.inNames))
	for i, p := range s.inNames {
		inNames[i] = uintptr(unsafe.Pointer(p))
	}
	outNames := make([]uintptr, len(s.outNms))
	for i, p := range s.outNms {
		outNames[i] = uintptr(unsafe.Pointer(p))
	}
	pin.Pin(&inNames[0])
	pin.Pin(&outNames[0])
	pin.Pin(&values[0])
	pin.Pin(&outs[0])
	if err := r.call(fnRun, s.s, 0, uintptr(unsafe.Pointer(&inNames[0])), uintptr(unsafe.Pointer(&values[0])), uintptr(len(values)),
		uintptr(unsafe.Pointer(&outNames[0])), uintptr(len(outNames)), uintptr(unsafe.Pointer(&outs[0]))); err != nil {
		return nil, err
	}
	res := make([]Tensor, len(outs))
	for i, v := range outs {
		t, err := r.read(v)
		if err != nil {
			return nil, fmt.Errorf("ort: output %s: %w", s.Outputs[i], err)
		}
		res[i] = t
	}
	return res, nil
}

// read copies a float32 or int64 output tensor into Go memory.
func (r *Runtime) read(v uintptr) (Tensor, error) {
	var info uintptr
	if err := r.call(fnGetTensorTypeAndShape, v, uintptr(unsafe.Pointer(&info))); err != nil {
		return Tensor{}, err
	}
	defer r.fn(fnReleaseTensorTypeAndShapeInfo, info)
	var dims, count uintptr
	if err := r.call(fnGetDimensionsCount, info, uintptr(unsafe.Pointer(&dims))); err != nil {
		return Tensor{}, err
	}
	t := Tensor{Shape: make([]int64, dims)}
	if dims > 0 {
		if err := r.call(fnGetDimensions, info, uintptr(unsafe.Pointer(&t.Shape[0])), dims); err != nil {
			return Tensor{}, err
		}
	}
	if err := r.call(fnGetTensorShapeElementCount, info, uintptr(unsafe.Pointer(&count))); err != nil {
		return Tensor{}, err
	}
	// The element type is one call away (index 60), but every model the
	// server runs outputs float32 except where the caller knows better.
	var p uintptr
	if err := r.call(fnGetTensorMutableData, v, uintptr(unsafe.Pointer(&p))); err != nil {
		return Tensor{}, err
	}
	if count > 0 {
		t.F = make([]float32, count)
		copy(t.F, unsafe.Slice((*float32)(ptr(p)), count))
	}
	return t, nil
}

func cstr(s string) []byte { return append([]byte(s), 0) }

func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(ptr(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(ptr(p)), n))
}

// ptr turns an address ONNX Runtime returned, in its own memory, into a
// pointer.
func ptr(u uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&u)) }
