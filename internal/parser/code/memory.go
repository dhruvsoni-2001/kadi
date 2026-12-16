package code

/*
#include <stddef.h>

void ts_set_allocator(void *(*)(size_t), void *(*)(size_t, size_t), void *(*)(void *, size_t), void (*)(void *));

static void use_c_memory(void) { ts_set_allocator(NULL, NULL, NULL, NULL); }
*/
import "C"

// The Go package for Tree-sitter sends every memory request from C through Go,
// which then calls malloc. Asking malloc directly is many times faster. Both
// sides still use malloc and free, so they can free each other's memory.
func init() { C.use_c_memory() }
