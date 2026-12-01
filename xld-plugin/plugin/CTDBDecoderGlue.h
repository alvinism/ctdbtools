//
//  Connects the Go core's decoder callbacks to XLD's decoder plugins, so the
//  core can read every format XLD can, without ffmpeg.
//

#import <Cocoa/Cocoa.h>

/* Looks up XLD's decoder center and registers the callbacks with the core.
   Call on the main thread after XLD has launched. Returns NO (and registers
   nothing) if this XLD version does not expose what we need. */
BOOL CTDBInstallXLDDecoders(void);

/* Forgets cached file information. Call before each run. */
void CTDBResetDecoderCache(void);
