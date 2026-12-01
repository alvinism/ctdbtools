//
//  The CTDB window: pick or drop a CUE file / folder, verify or repair it, read
//  the report. One shared window, one run at a time.
//

#import <Cocoa/Cocoa.h>

@interface CTDBVerifyWindowController : NSWindowController

+ (instancetype)sharedController;

/* Shows the window and verifies path (a .cue file or a folder). completion,
   if given, is called on the main thread with the report (whatever was
   printed, even on failure) and an error message, or nil on success. */
- (void)verifyPath:(NSString *)path completion:(void (^)(NSString *report, NSString *error))completion;

/* Same, for a repair. The repaired files go to outputDir, or to a "_repaired"
   folder beside the rip when it is nil. With interactive NO nothing is asked:
   the first usable CTDB entry is taken. A lossy output format is refused. */
- (void)repairPath:(NSString *)path outputDir:(NSString *)outputDir interactive:(BOOL)interactive
		completion:(void (^)(NSString *report, NSString *error))completion;

/* The dialog the Repair… button shows for path (destination and format),
   built but not run. For tests. */
- (NSAlert *)repairDialogForPath:(NSString *)path;

/* YES if path is something the verifier accepts. */
+ (BOOL)canVerifyPath:(NSString *)path;

@end
