package cdeps_embed

// #include "cdeps_embed.h"
// int cdeps_embed_initialized;
import "C"

func NativeInitialized() bool {
	return C.cdeps_embed_initialized != 0
}
