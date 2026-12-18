package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// browserArguments keep the page from connecting to anything: no name has an
// address. They also turn off the services of the browser part of Windows, and
// its crash reports, which could contain code. Microsoft gives no way to turn
// off the basic diagnostic data that this part sends about itself.
var browserArguments = []string{
	`--host-resolver-rules="MAP * ~NOTFOUND"`,
	"--disable-background-networking", "--disable-component-update", "--disable-domain-reliability", "--disable-sync",
	"--no-pings", "--disable-breakpad", "--disable-crash-reporter", "--disable-features=msSmartScreenProtection,msEdgeIdentityFeatures",
}

const (
	classStyle     = 3 // draw again when the size changes
	overlapped     = 0x00CF0000
	useDefault     = 0x80000000
	clipChildren   = 0x02000000
	messageDestroy = 0x0002
	messageMove    = 0x0003
	messageSize    = 0x0005
	messageFocus   = 0x0007
	messageClose   = 0x0010
	messageLimits  = 0x0024
	messageScale   = 0x02E0
	messageTask    = 0x8000 // ours
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	gdi32   = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi  = windows.NewLazySystemDLL("dwmapi.dll")
	shlwapi = windows.NewLazySystemDLL("shlwapi.dll")
	ole32   = windows.NewLazySystemDLL("ole32.dll")

	defaultProcedure = user32.NewProc("DefWindowProcW")
	postMessage      = user32.NewProc("PostMessageW")
	memoryStream     = shlwapi.NewProc("SHCreateMemStream")
)

type window struct {
	app    *app
	ctx    context.Context
	handle uintptr

	// Only the thread of the window uses these.
	environment, controller, page *object
	failed                        error
	scriptDone                    uintptr                  // the handler for the answer of a script
	answered                      func(ok bool, js string) // what to do with that answer
	asking                        bool                     // the page is being asked whether to close

	mu    sync.Mutex
	tasks []func()
}

// Run shows the window until the user closes it or ctx ends.
func Run(ctx context.Context, o Options) (err error) {
	runtime.LockOSThread() // a window belongs to the thread that made it
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return fmt.Errorf("start the window: %w", err)
	}
	defer windows.CoUninitialize()

	ctx, cancel := context.WithCancel(ctx)
	a := newApp(o)
	w := &window{app: a, ctx: ctx}
	a.ask = func(title string) (string, error) { return chooseFolder(w.handle, title) }
	a.title = func(name string) { w.do(func() { w.setTitle(name + " - kadi") }) }
	a.quit = func() { w.do(func() { user32.NewProc("DestroyWindow").Call(w.handle) }) }
	defer func() {
		cancel()
		err = errors.Join(err, a.close())
	}()
	if err := w.create(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() {
		w.do(func() { user32.NewProc("DestroyWindow").Call(w.handle) })
	})
	defer stop()

	err = webviewloader.CreateCoreWebView2EnvironmentWithOptions(w,
		webviewloader.WithUserDataFolder(filepath.Join(o.Data, "window")),
		webviewloader.WithAdditionalBrowserArguments(strings.Join(browserArguments, " ")))
	if err != nil {
		return fmt.Errorf("the Microsoft Edge WebView2 Runtime, which shows the window, can't start: %w", err)
	}
	var message struct {
		window        uintptr
		id            uint32
		first, second uintptr
		time          uint32
		x, y          int32
		private       uint32
		_             uint32
	}
	next, translate, dispatch := user32.NewProc("GetMessageW"), user32.NewProc("TranslateMessage"), user32.NewProc("DispatchMessageW")
	for {
		if r, _, _ := next.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0); int32(r) <= 0 {
			break
		}
		translate.Call(uintptr(unsafe.Pointer(&message)))
		dispatch.Call(uintptr(unsafe.Pointer(&message)))
	}
	return w.failed
}

// do runs a task on the thread of the window.
func (w *window) do(task func()) {
	w.mu.Lock()
	w.tasks = append(w.tasks, task)
	w.mu.Unlock()
	postMessage.Call(w.handle, messageTask, 0, 0)
}

// fail ends the app because the window can't work.
func (w *window) fail(err error) {
	if w.failed == nil {
		w.failed = err
	}
	user32.NewProc("DestroyWindow").Call(w.handle)
}

func (w *window) create() error {
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // -4: sharp on every screen
	var module windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &module); err != nil {
		return err
	}
	icon, _, _ := user32.NewProc("LoadIconW").Call(uintptr(module), 1)
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	brush, _, _ := gdi32.NewProc("CreateSolidBrush").Call(0x141110) // the colour of the page
	name := windows.StringToUTF16Ptr("kadi")
	class := struct {
		size, style                      uint32
		procedure                        uintptr
		classExtra, windowExtra          int32
		module, icon, cursor, background uintptr
		menu, name                       *uint16
		smallIcon                        uintptr
	}{style: classStyle, procedure: syscall.NewCallback(w.message), module: uintptr(module), icon: icon, cursor: cursor,
		background: brush, name: name, smallIcon: icon}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); r == 0 {
		return fmt.Errorf("make the window: %w", err)
	}
	screen, _, _ := user32.NewProc("GetDpiForSystem").Call()
	if screen == 0 {
		screen = 96
	}
	handle, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		overlapped|clipChildren, useDefault, useDefault, 1400*screen/96, 880*screen/96, 0, 0, uintptr(module), 0)
	if handle == 0 {
		return fmt.Errorf("make the window: %w", err)
	}
	w.handle = handle
	dark := uint32(1)
	dwmapi.NewProc("DwmSetWindowAttribute").Call(handle, 20, uintptr(unsafe.Pointer(&dark)), 4)
	user32.NewProc("ShowWindow").Call(handle, 1)
	user32.NewProc("SetForegroundWindow").Call(handle)
	return nil
}

func (w *window) setTitle(title string) {
	if text, err := windows.UTF16PtrFromString(title); err == nil {
		user32.NewProc("SetWindowTextW").Call(w.handle, uintptr(unsafe.Pointer(text)))
	}
}

// message handles what Windows tells the window.
func (w *window) message(handle uintptr, id uint32, first uintptr, second unsafe.Pointer) uintptr {
	switch id {
	case messageTask:
		w.mu.Lock()
		tasks := w.tasks
		w.tasks = nil
		w.mu.Unlock()
		for _, task := range tasks {
			task()
		}
		return 0
	case messageSize:
		w.fit()
		return 0
	case messageMove:
		if w.controller != nil {
			w.controller.call(23)
		}
	case messageFocus:
		if w.controller != nil {
			w.controller.call(12, 0)
		}
		return 0
	case messageLimits:
		(*[5][2]int32)(second)[3] = [2]int32{700, 480} // the smallest size
		return 0
	case messageScale: // moved to a screen with another scale
		r := (*[4]int32)(second)
		user32.NewProc("SetWindowPos").Call(handle, 0, uintptr(r[0]), uintptr(r[1]), uintptr(r[2]-r[0]), uintptr(r[3]-r[1]), 0x14)
		return 0
	case messageClose:
		if w.app.running() > 0 {
			w.askToClose()
			return 0
		}
	case messageDestroy:
		if w.controller != nil {
			w.controller.call(24)
			w.controller = nil
		}
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	r, _, _ := defaultProcedure.Call(handle, uintptr(id), first, uintptr(second))
	return r
}

// askToClose asks whether to stop the programs that still run in the
// terminals. The page asks, in the look of the app. If it can't answer soon, a
// box of Windows asks instead, so that the window can always be closed.
func (w *window) askToClose() {
	if w.asking {
		return
	}
	if w.page == nil {
		w.askInBox()
		return
	}
	w.asking = true
	done := false
	finish := func(ok bool) {
		if done {
			return
		}
		done, w.asking, w.answered = true, false, nil
		if !ok {
			w.askInBox()
		}
	}
	wait := time.AfterFunc(2*time.Second, func() { w.do(func() { finish(false) }) })
	w.answered = func(ok bool, js string) {
		wait.Stop()
		finish(ok && js == "true")
	}
	script := windows.StringToUTF16Ptr(`typeof askToClose === "function" && askToClose()`)
	if err := w.page.call(29, uintptr(unsafe.Pointer(script)), w.scriptDone); err != nil {
		wait.Stop()
		finish(false)
	}
}

// askInBox asks with a box of Windows, and closes if the user agrees.
func (w *window) askInBox() {
	n := w.app.running()
	if n == 0 || w.confirm(fmt.Sprintf("%d %s still running in kadi's terminals. Closing kadi stops %s.\n\nClose kadi?",
		n, map[bool]string{true: "program is", false: "programs are"}[n == 1], map[bool]string{true: "it", false: "them"}[n == 1])) {
		user32.NewProc("DestroyWindow").Call(w.handle)
	}
}

func (w *window) confirm(question string) bool {
	text, _ := windows.UTF16PtrFromString(question)
	const yesNo, warning, yes = 4, 0x30, 6
	answer, _ := windows.MessageBox(windows.HWND(w.handle), text, windows.StringToUTF16Ptr("kadi"), yesNo|warning)
	return answer == yes
}

// fit makes the page as large as the window.
func (w *window) fit() {
	if w.controller == nil {
		return
	}
	var area [4]int32
	user32.NewProc("GetClientRect").Call(w.handle, uintptr(unsafe.Pointer(&area)))
	w.controller.call(6, uintptr(unsafe.Pointer(&area)))
}

// EnvironmentCompleted is called when the browser part is ready.
func (w *window) EnvironmentCompleted(code webviewloader.HRESULT, e *webviewloader.ICoreWebView2Environment) webviewloader.HRESULT {
	if code < 0 || e == nil {
		w.fail(fmt.Errorf("start the page: %w", syscall.Errno(uint32(code))))
		return 0
	}
	w.environment = (*object)(unsafe.Pointer(e))
	w.environment.retain()
	err := w.environment.call(3, w.handle, newHandler(func(result uintptr, controller *object) {
		if int32(result) < 0 || controller == nil {
			w.fail(fmt.Errorf("start the page: %w", syscall.Errno(uint32(result))))
			return
		}
		controller.retain()
		w.controller = controller
		if err := w.load(); err != nil {
			w.fail(fmt.Errorf("start the page: %w", err))
		}
	}))
	if err != nil {
		w.fail(fmt.Errorf("start the page: %w", err))
	}
	return 0
}

// load sets the page up and opens it.
func (w *window) load() error {
	if colour := w.controller.as("{c979903e-d4ca-4228-92eb-47ee3fa96eab}"); colour != nil {
		colour.call(27, 0xFF|0x10<<8|0x11<<16|0x14<<24) // no white flash at the start
		colour.release()
	}
	if err := w.controller.call(25, uintptr(unsafe.Pointer(&w.page))); err != nil {
		return err
	}
	var settings *object
	if err := w.page.call(3, uintptr(unsafe.Pointer(&settings))); err != nil {
		return err
	}
	defer settings.release()
	off := []int{6, 10, 16, 18, 20} // messages, status bar, objects of the program, zoom, error page
	if !debug {
		off = append(off, 12, 14) // developer tools, menu of the browser
	}
	for _, function := range off {
		if err := settings.call(function, 0); err != nil {
			return err
		}
	}
	// Keys such as Ctrl+R belong to the terminal, not to a browser.
	if keys := settings.as("{fdb5ab74-af33-4854-84f0-0a631deb5eba}"); keys != nil {
		keys.call(24, 0)
		keys.release()
	}
	if passwords := settings.as("{cb56846c-4168-4d53-b04f-03b6d6796ff2}"); passwords != nil {
		passwords.call(26, 0)
		passwords.call(28, 0)
		passwords.release()
	}

	w.scriptDone = newHandler(func(code uintptr, result *object) {
		// The answer is the result of the script as JSON. Windows keeps the text.
		ok := int32(code) >= 0 && result != nil
		js := ""
		if ok {
			js = windows.UTF16PtrToString((*uint16)(unsafe.Pointer(result)))
		}
		if w.answered != nil {
			w.answered(ok, js)
		}
	})

	var token int64
	for function, handle := range map[int]func(uintptr, *object){
		55: func(_ uintptr, args *object) { w.requested(args) },
		44: func(_ uintptr, args *object) { // the page wants a new window, for a link in a terminal
			args.call(6, 1)
			if address, err := args.text(3); err == nil {
				openLink(address)
			}
		},
		23: func(_ uintptr, args *object) { // the page wants the camera or the like
			const clipboard, allow, deny = 6, 1, 2
			var kind, answer uint32 = 0, deny
			if args.call(4, uintptr(unsafe.Pointer(&kind))) == nil && kind == clipboard {
				answer = allow // to paste in a terminal
			}
			args.call(7, uintptr(answer))
		},
		25: func(uintptr, *object) { w.do(func() { w.page.call(31) }) }, // the page crashed; load it again
	} {
		if err := w.page.call(function, newHandler(handle), uintptr(unsafe.Pointer(&token))); err != nil {
			return err
		}
	}
	const everything = 0
	if err := w.page.call(57, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("*"))), everything); err != nil {
		return err
	}
	w.fit()
	w.controller.call(12, 0)
	address := strings.Replace(w.app.server.Address(), "/#", "/?app#", 1)
	return w.page.call(5, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(address))))
}

// openLink opens a web address in the user's browser.
func openLink(address string) {
	if u, err := url.Parse(address); err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return
	}
	if command := exec.Command("rundll32", "url.dll,FileProtocolHandler", address); command.Start() == nil {
		go command.Wait() // only to clean up after it
	}
}

// requested answers a request of the page. It gets every one, also those to
// other addresses, which the server refuses.
func (w *window) requested(args *object) {
	r, err := w.request(args)
	if err != nil {
		w.respond(args, &answer{code: http.StatusBadRequest, header: http.Header{}})
		return
	}
	var later *object
	if args.call(6, uintptr(unsafe.Pointer(&later))) != nil {
		return
	}
	args.retain()
	go func() {
		result := &answer{code: http.StatusOK, header: http.Header{}}
		w.app.server.ServeHTTP(result, r)
		w.do(func() {
			w.respond(args, result)
			later.call(3)
			later.release()
			args.release()
		})
	}()
}

func (w *window) request(args *object) (*http.Request, error) {
	var request, headers, body *object
	if err := args.call(3, uintptr(unsafe.Pointer(&request))); err != nil {
		return nil, err
	}
	defer request.release()
	address, err := request.text(3)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	method, err := request.text(5)
	if err != nil {
		return nil, err
	}
	r := (&http.Request{Method: method, URL: u, Host: u.Host, Header: http.Header{}, Body: http.NoBody}).WithContext(w.ctx)
	if err := request.call(9, uintptr(unsafe.Pointer(&headers))); err != nil {
		return nil, err
	}
	defer headers.release()
	if token, err := headers.textOf(3, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Authorization")))); err == nil {
		r.Header.Set("Authorization", token)
	}
	if err := request.call(7, uintptr(unsafe.Pointer(&body))); err != nil || body == nil {
		return r, err
	}
	defer body.release()
	var data []byte
	part := make([]byte, 32<<10)
	for {
		var n uint32
		err := body.call(3, uintptr(unsafe.Pointer(&part[0])), uintptr(len(part)), uintptr(unsafe.Pointer(&n)))
		data = append(data, part[:n]...)
		if err != nil || n == 0 {
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(data)), int64(len(data))
			return r, err
		}
	}
}

func (w *window) respond(args *object, a *answer) {
	var stream, response *object
	if len(a.body) > 0 {
		s, _, _ := memoryStream.Call(uintptr(unsafe.Pointer(&a.body[0])), uintptr(len(a.body)))
		stream = *(**object)(unsafe.Pointer(&s))
	}
	defer stream.release()
	var headers strings.Builder
	a.header.Write(&headers)
	err := w.environment.call(4, uintptr(unsafe.Pointer(stream)), uintptr(a.code),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(http.StatusText(a.code)))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(strings.TrimSpace(headers.String())))), uintptr(unsafe.Pointer(&response)))
	if err == nil {
		args.call(5, uintptr(unsafe.Pointer(response)))
		response.release()
	}
}

// answer collects what the server writes.
type answer struct {
	code   int
	header http.Header
	body   []byte
	sent   bool
}

func (a *answer) Header() http.Header { return a.header }

func (a *answer) WriteHeader(code int) {
	if !a.sent {
		a.code, a.sent = code, true
	}
}

func (a *answer) Write(p []byte) (int, error) {
	a.sent = true
	a.body = append(a.body, p...)
	return len(p), nil
}

// chooseFolder shows the folder dialog of Windows over the window.
func chooseFolder(owner uintptr, title string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return "", err
	}
	defer windows.CoUninitialize()
	class := windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	id := windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	var dialog, item *object
	const inProcess = 1
	if r, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&class)), 0, inProcess, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&dialog))); int32(r) < 0 {
		return "", fmt.Errorf("show the folder dialog: %w", syscall.Errno(uint32(r)))
	}
	defer dialog.release()
	const pickFolders, onlyFiles = 0x20, 0x40
	var options uint32
	if err := dialog.call(10, uintptr(unsafe.Pointer(&options))); err != nil {
		return "", err
	}
	if err := dialog.call(9, uintptr(options|pickFolders|onlyFiles)); err != nil {
		return "", err
	}
	dialog.call(17, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(title))))
	if err := dialog.call(3, owner); errors.Is(err, syscall.Errno(0x800704C7)) {
		return "", nil // cancelled
	} else if err != nil {
		return "", fmt.Errorf("show the folder dialog: %w", err)
	}
	if err := dialog.call(20, uintptr(unsafe.Pointer(&item))); err != nil {
		return "", err
	}
	defer item.release()
	const path = 0x80058000
	return item.textOf(5, path)
}
