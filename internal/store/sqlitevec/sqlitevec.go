// Package sqlitevec adds the sqlite-vec vector search extension to every
// SQLite connection opened after Register is called.
//
// The C source is copied unchanged from the sqlite-vec release. sqlite3.h must
// come from the same SQLite version as the database driver.
package sqlitevec

/*
#cgo CFLAGS: -DSQLITE_CORE -DSQLITE_VEC_STATIC
#cgo linux LDFLAGS: -lm
#include "sqlite3.h"
#include "sqlite-vec.h"

static int kadi_register_vec(void) {
	return sqlite3_auto_extension((void (*)(void))sqlite3_vec_init);
}
*/
import "C"

import (
	"fmt"
	"sync"

	// The driver provides the SQLite library that the C code links against.
	_ "github.com/WissCore/go-sqlcipher/v4"
)

// Register enables sqlite-vec for new connections. It is safe to call more
// than once.
var Register = sync.OnceValue(func() error {
	if rc := C.kadi_register_vec(); rc != C.SQLITE_OK {
		return fmt.Errorf("register sqlite-vec: SQLite error %d", int(rc))
	}
	return nil
})
