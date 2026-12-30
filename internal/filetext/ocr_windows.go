package filetext

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Text recognition with what Windows brings along (Windows.Media.Ocr), without cgo and without network. It gets bare
// grey pixels, never a file: those are decoded in Go or in the sandbox of PDFium, so no codec of Windows sees a byte
// of an attachment. The languages are those of the user in Windows.

var (
	combase               = windows.NewLazySystemDLL("combase.dll")
	roInitialize          = combase.NewProc("RoInitialize")
	roGetActivation       = combase.NewProc("RoGetActivationFactory")
	windowsCreateString   = combase.NewProc("WindowsCreateString")
	windowsDeleteString   = combase.NewProc("WindowsDeleteString")
	windowsGetStringRawBf = combase.NewProc("WindowsGetStringRawBuffer")

	iidOcrEngineStatics     = windows.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidSoftwareBitmapStatic = windows.GUID{Data1: 0xdf0385db, Data2: 0x672f, Data3: 0x4a9d, Data4: [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	iidCryptoBufferStatics  = windows.GUID{Data1: 0x320b7e22, Data2: 0x3cb0, Data3: 0x4cdf, Data4: [8]byte{0x86, 0x63, 0x1d, 0x28, 0x91, 0x00, 0x65, 0xeb}}
	iidAsyncInfo            = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// Places in the tables of the interfaces (0 to 5 are those of IInspectable), from the headers of the Windows SDK
const (
	vtQueryInterface = 0
	vtRelease        = 2

	vtMaxImageDimension  = 6  // IOcrEngineStatics
	vtFromUserLanguages  = 10 // IOcrEngineStatics
	vtRecognizeAsync     = 6  // IOcrEngine
	vtResultLines        = 6  // IOcrResult
	vtLineText           = 7  // IOcrLine
	vtVectorGetAt        = 6  // IVectorView
	vtVectorSize         = 7  // IVectorView
	vtCopyFromBuffer     = 9  // ISoftwareBitmapStatics
	vtBufferFromBytes    = 9  // ICryptographicBufferStatics
	vtAsyncStatus        = 7  // IAsyncInfo
	vtAsyncCancel        = 9  // IAsyncInfo
	vtOperationGetResult = 8  // IAsyncOperation

	pixelGray8 = 62
)

// object: a COM object
type object struct{ vtbl *[64]uintptr }

func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("HRESULT %#x", uint32(r))
	}
	return nil
}

func (o *object) release() {
	if o != nil {
		o.call(vtRelease)
	}
}

// get calls a method whose last argument takes the object it returns
func (o *object) get(method int, args ...uintptr) (*object, error) {
	var out *object
	err := o.call(method, append(args, uintptr(unsafe.Pointer(&out)))...)
	if err == nil && out == nil {
		err = errors.New("kein Objekt")
	}
	return out, err
}

func factory(class string, iid *windows.GUID) (*object, error) {
	name, err := windows.UTF16FromString(class)
	if err != nil {
		return nil, err
	}
	var h uintptr
	if r, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&h))); int32(r) < 0 {
		return nil, fmt.Errorf("HRESULT %#x", uint32(r))
	}
	defer windowsDeleteString.Call(h)
	var out *object
	if r, _, _ := roGetActivation.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); int32(r) < 0 {
		return nil, fmt.Errorf("%s: HRESULT %#x", class, uint32(r))
	}
	return out, nil
}

type ocr struct {
	engine, bitmaps, buffers *object
	max                      int
}

// newOCR: nil and an error if this Windows has no text recognition for a language of the user
func newOCR() (recognizer, error) {
	runtime.LockOSThread() // the child does everything on this one thread
	if err := roInitialize.Find(); err != nil {
		return nil, err
	}
	if r, _, _ := roInitialize.Call(1); int32(r) < 0 { // multithreaded
		return nil, fmt.Errorf("RoInitialize: HRESULT %#x", uint32(r))
	}
	statics, err := factory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
	if err != nil {
		return nil, err
	}
	defer statics.release()
	o := &ocr{}
	var side uint32
	if err := statics.call(vtMaxImageDimension, uintptr(unsafe.Pointer(&side))); err != nil {
		return nil, err
	}
	o.max = int(side)
	if o.engine, err = statics.get(vtFromUserLanguages); err != nil {
		return nil, err
	}
	if o.bitmaps, err = factory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapStatic); err != nil {
		return nil, err
	}
	if o.buffers, err = factory("Windows.Security.Cryptography.CryptographicBuffer", &iidCryptoBufferStatics); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *ocr) maxSide() int { return min(o.max, sideMax) }

// text recognises the text of an image, one line per line; end: until then it has time
func (o *ocr) text(img *image.Gray, end time.Time) (string, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 || img.Stride != w {
		return "", errors.New("Bild leer")
	}
	buffer, err := o.buffers.get(vtBufferFromBytes, uintptr(w*h), uintptr(unsafe.Pointer(&img.Pix[0])))
	runtime.KeepAlive(img)
	if err != nil {
		return "", err
	}
	defer buffer.release()
	bitmap, err := o.bitmaps.get(vtCopyFromBuffer, uintptr(unsafe.Pointer(buffer)), pixelGray8, uintptr(w), uintptr(h))
	if err != nil {
		return "", err
	}
	defer bitmap.release()
	op, err := o.engine.get(vtRecognizeAsync, uintptr(unsafe.Pointer(bitmap)))
	if err != nil {
		return "", err
	}
	defer op.release()
	info, err := op.get(vtQueryInterface, uintptr(unsafe.Pointer(&iidAsyncInfo)))
	if err != nil {
		return "", err
	}
	defer info.release()
	for {
		var status int32 // 0 started, 1 completed, 2 cancelled, 3 error
		if err := info.call(vtAsyncStatus, uintptr(unsafe.Pointer(&status))); err != nil {
			return "", err
		}
		if status == 1 {
			break
		}
		if status != 0 {
			return "", errors.New("Texterkennung fehlgeschlagen")
		}
		if time.Now().After(end) {
			info.call(vtAsyncCancel)
			return "", errTime
		}
		time.Sleep(5 * time.Millisecond)
	}
	result, err := op.get(vtOperationGetResult)
	if err != nil {
		return "", err
	}
	defer result.release()
	lines, err := result.get(vtResultLines)
	if err != nil {
		return "", err
	}
	defer lines.release()
	var n uint32
	if err := lines.call(vtVectorSize, uintptr(unsafe.Pointer(&n))); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i := range n {
		line, err := lines.get(vtVectorGetAt, uintptr(i))
		if err != nil {
			return "", err
		}
		var s uintptr
		err = line.call(vtLineText, uintptr(unsafe.Pointer(&s)))
		line.release()
		if err != nil {
			return "", err
		}
		sb.WriteString(hstring(s))
		sb.WriteByte('\n')
	}
	return sb.String(), nil
}

// hstring reads and frees a string of Windows
func hstring(h uintptr) string {
	if h == 0 {
		return ""
	}
	defer windowsDeleteString.Call(h)
	var n uint32
	p, _, _ := windowsGetStringRawBf.Call(h, uintptr(unsafe.Pointer(&n)))
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), n))
}
