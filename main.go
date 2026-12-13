/**
 * [INPUT]: AppKit 与系统网络事件、启动参数和单实例锁
 * [OUTPUT]: 运行菜单栏，向主线程投递界面更新
 * [POS]: Go 与 macOS 之间唯一的跨语言入口
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework SystemConfiguration -framework AppKit -framework UniformTypeIdentifiers
#include <stdlib.h>
void runDesktop(int background);
void updateDesktop(const char *json);
*/
import "C"
import (
	"encoding/json"
	"log"
	"os"
	"runtime"
	"slices"
	"unsafe"

	"cf-auto-go/internal/engine"
)

var desktop *app

func init() { runtime.LockOSThread() }

func main() {
	unlock, err := engine.SingleInstanceLock()
	if err != nil {
		log.Fatal(err)
	}
	defer unlock()
	wd, err := engine.AppHome()
	if err != nil {
		log.Fatal(err)
	}
	desktop = newApp(wd, post)
	var background C.int
	if slices.Contains(os.Args[1:], "--background") {
		background = 1
	}
	C.runDesktop(background)
}

func post(event any) {
	data, err := json.Marshal(event)
	if err != nil {
		log.Print(err)
		return
	}
	raw := C.CString(string(data))
	defer C.free(unsafe.Pointer(raw))
	C.updateDesktop(raw)
}

//export desktopAction
func desktopAction(command, value *C.char) {
	desktop.submit(C.GoString(command), C.GoString(value))
}
