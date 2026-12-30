package filetext

import (
	"errors"
	"image"
	"runtime"
	"strings"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Text recognition with what macOS brings along (Vision), without cgo (purego) and without network. As under Windows it
// gets bare grey pixels, never a file, so no codec of macOS sees a byte of an attachment.

// recognitionLanguages: the first one counts most, and umlauts need German
var recognitionLanguages = []string{"de-DE", "en-US"}

type ocr struct {
	languages objc.ID // NSArray, kept until the process ends

	dataCreate       func(allocator uintptr, bytes []byte, length int) uintptr
	release          func(uintptr)
	providerWithData func(data uintptr) uintptr
	greyColours      func() uintptr
	imageCreate      func(w, h, bitsPerComponent, bitsPerPixel, bytesPerRow uint, colours uintptr, info uint32,
		provider, decode uintptr, interpolate bool, intent int32) uintptr
}

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func goString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, sel("UTF8String"))
}

// withPool: what the frameworks make along the way is freed at the end.
func withPool(f func()) {
	runtime.LockOSThread() // a pool belongs to its thread
	defer runtime.UnlockOSThread()
	pool := class("NSAutoreleasePool").Send(sel("new"))
	defer pool.Send(sel("drain"))
	f()
}

// newOCR: nil and an error if this macOS has no text recognition
func newOCR() (recognizer, error) {
	lib := map[string]uintptr{}
	for _, f := range []string{"CoreFoundation", "Foundation", "CoreGraphics", "Vision"} {
		h, err := purego.Dlopen("/System/Library/Frameworks/"+f+".framework/"+f, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return nil, err
		}
		lib[f] = h
	}
	if class("VNRecognizeTextRequest") == 0 || class("VNImageRequestHandler") == 0 {
		return nil, errors.New("keine Texterkennung")
	}
	o := &ocr{}
	purego.RegisterLibFunc(&o.dataCreate, lib["CoreFoundation"], "CFDataCreate")
	purego.RegisterLibFunc(&o.release, lib["CoreFoundation"], "CFRelease")
	purego.RegisterLibFunc(&o.providerWithData, lib["CoreGraphics"], "CGDataProviderCreateWithCFData")
	purego.RegisterLibFunc(&o.greyColours, lib["CoreGraphics"], "CGColorSpaceCreateDeviceGray")
	purego.RegisterLibFunc(&o.imageCreate, lib["CoreGraphics"], "CGImageCreate")
	withPool(func() {
		o.languages = class("NSMutableArray").Send(sel("new"))
		for _, l := range recognitionLanguages {
			o.languages.Send(sel("addObject:"), class("NSString").Send(sel("stringWithUTF8String:"), l))
		}
	})
	return o, nil
}

func (o *ocr) maxSide() int { return sideMax }

// cgImage: the pixels as a CGImage, to be released; 0 if that fails
func (o *ocr) cgImage(img *image.Gray) uintptr {
	data := o.dataCreate(0, img.Pix, len(img.Pix)) // a copy
	if data == 0 {
		return 0
	}
	defer o.release(data)
	provider := o.providerWithData(data)
	if provider == 0 {
		return 0
	}
	defer o.release(provider)
	colours := o.greyColours()
	if colours == 0 {
		return 0
	}
	defer o.release(colours)
	return o.imageCreate(uint(img.Rect.Dx()), uint(img.Rect.Dy()), 8, 8, uint(img.Stride), colours, 0, provider, 0, false, 0)
}

// text recognises the text of an image, one line per line; end: until then it has time
func (o *ocr) text(img *image.Gray, end time.Time) (text string, err error) {
	if img.Rect.Empty() || img.Stride != img.Rect.Dx() || len(img.Pix) != img.Rect.Dx()*img.Rect.Dy() {
		return "", errors.New("Bild leer")
	}
	left := time.Until(end)
	if left <= 0 {
		return "", errTime
	}
	withPool(func() {
		picture := o.cgImage(img)
		if picture == 0 {
			err = errors.New("kein Bild")
			return
		}
		defer o.release(picture)
		request := class("VNRecognizeTextRequest").Send(sel("new"))
		defer request.Send(sel("release"))
		const accurate = 0 // VNRequestTextRecognitionLevelAccurate
		request.Send(sel("setRecognitionLevel:"), accurate)
		request.Send(sel("setRecognitionLanguages:"), o.languages)
		request.Send(sel("setUsesLanguageCorrection:"), true)
		handler := class("VNImageRequestHandler").Send(sel("alloc")).
			Send(sel("initWithCGImage:options:"), picture, class("NSDictionary").Send(sel("dictionary")))
		if handler == 0 {
			err = errors.New("kein Bild")
			return
		}
		defer handler.Send(sel("release"))

		// performRequests returns only once it is done, so the time limit cancels it from another thread
		cancelled := make(chan struct{})
		timer := time.AfterFunc(left, func() {
			defer close(cancelled)
			request.Send(sel("cancel"))
		})
		requests := class("NSArray").Send(sel("arrayWithObject:"), request)
		var problem objc.ID
		ok := objc.Send[bool](handler, sel("performRequests:error:"), requests, &problem)
		if !timer.Stop() {
			<-cancelled // the request must not be released before
			err = errTime
			return
		}
		if !ok {
			err = errors.New("Texterkennung fehlgeschlagen")
			if problem != 0 {
				err = errors.New("Texterkennung: " + goString(problem.Send(sel("localizedDescription"))))
			}
			return
		}
		var sb strings.Builder
		lines := request.Send(sel("results"))
		for i := range objc.Send[uint](lines, sel("count")) {
			best := lines.Send(sel("objectAtIndex:"), i).Send(sel("topCandidates:"), uint(1)).Send(sel("firstObject"))
			if best != 0 {
				sb.WriteString(goString(best.Send(sel("string"))))
				sb.WriteByte('\n')
			}
		}
		text = sb.String()
	})
	return text, err
}
