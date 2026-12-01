//
//  Writes repaired audio through XLD: each damaged source file becomes one
//  ordinary XLD conversion task, read through XLDCTDBRepairDecoder and encoded
//  with the output format currently selected in XLD.
//

#import <Cocoa/Cocoa.h>
#import "libctdbbridge.h"

/* Fills in the callbacks for CTDBRepair. `confirm` is called on the main thread
   just before the files are written, with a description of what will happen;
   return NO to abort. `choose` picks one of several CTDB entries listed in the
   report (1-based), or 0 to abort. Both may be nil (accept / first). */
void CTDBRepairHostInit(CTDBRepairHost *host, CTDBProgressFunc progress, void *progressContext,
						BOOL (^confirm)(NSString *summary),
						int (^choose)(NSString *report, int count));

/* Checks the output format selected in XLD. Returns nil if a repair can be
   written with it, else why not: a repair must reproduce the disc exactly, so
   lossy formats and settings that change the audio are refused. *formatName is
   set to the format's name when it is known. Main thread only. */
NSString *CTDBRepairOutputProblem(NSString **formatName);

/* Asks XLD to stop the repair tasks that are being written, if any. */
void CTDBRepairWriterCancel(void);
