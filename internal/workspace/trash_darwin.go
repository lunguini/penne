package workspace

import (
	"errors"
	"fmt"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
)

var (
	foundationOnce    sync.Once
	foundationErr     error
	selAlloc          = objc.RegisterName("alloc")
	selInit           = objc.RegisterName("init")
	selDrain          = objc.RegisterName("drain")
	selDefaultManager = objc.RegisterName("defaultManager")
	selStringWithUTF8 = objc.RegisterName("stringWithUTF8String:")
	selFileURL        = objc.RegisterName("fileURLWithPath:")
	selTrashItem      = objc.RegisterName("trashItemAtURL:resultingItemURL:error:")
	selLocalizedDesc  = objc.RegisterName("localizedDescription")
)

func moveToTrash(path string) error {
	foundationOnce.Do(func() {
		_, foundationErr = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	})
	if foundationErr != nil {
		return foundationErr
	}
	managerClass := objc.GetClass("NSFileManager")
	stringClass := objc.GetClass("NSString")
	urlClass := objc.GetClass("NSURL")
	if managerClass == 0 || stringClass == 0 || urlClass == 0 {
		return errors.New("Foundation's file manager is unavailable")
	}
	runtime.LockOSThread() // the autorelease pool is the thread's
	defer runtime.UnlockOSThread()
	poolClass := objc.GetClass("NSAutoreleasePool")
	if poolClass == 0 {
		return errors.New("Foundation's autorelease pool is unavailable")
	}
	pool := objc.ID(poolClass).Send(selAlloc).Send(selInit)
	defer pool.Send(selDrain)
	manager := objc.ID(managerClass).Send(selDefaultManager)
	name := objc.ID(stringClass).Send(selStringWithUTF8, path)
	url := objc.ID(urlClass).Send(selFileURL, name)
	var result, failure objc.ID
	if objc.Send[bool](manager, selTrashItem, url, &result, &failure) {
		return nil
	}
	if failure != 0 {
		message := cstrings.NSStringToString(failure.Send(selLocalizedDesc))
		if message != "" {
			return errors.New(message)
		}
	}
	return fmt.Errorf("could not move %q to Trash", path)
}
