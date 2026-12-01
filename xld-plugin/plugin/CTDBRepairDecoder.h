//
//  A decoder XLD's converter can read from, which yields a source file's audio
//  with CTDB corrections applied. XLD creates it by class and opens it by path,
//  so the corrections for each path are registered beforehand.
//

#import <Cocoa/Cocoa.h>

/* Corrections for one source file, and what a decode of it has done so far. */
@interface CTDBRepairJob : NSObject
- (instancetype)initWithPositions:(const int *)positions magnitudes:(const unsigned short *)magnitudes count:(int)count;
@property (readonly) int count;
@property (readonly) int applied;          /* corrections applied so far, in order */
@property (readonly) long long frames;     /* frames delivered so far */
@end

@interface XLDCTDBRepairDecoder : NSObject
+ (void)registerJob:(CTDBRepairJob *)job forPath:(NSString *)path;
+ (void)unregisterPath:(NSString *)path;
@end
