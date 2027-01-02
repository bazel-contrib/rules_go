#include "cdeps_embed.h"

__attribute__((constructor)) void init_cdeps_embed(void) {
    cdeps_embed_initialized = 1;
}
