//
//  The parts of XLD we call, declared so the compiler knows the signatures.
//  The objects are XLD's own; every lookup is checked at runtime.
//

#import <Cocoa/Cocoa.h>

/* XLD's XLDDecoder protocol, as implemented by its decoder plugins. */
@protocol CTDBXLDDecoderMethods
- (BOOL)openFile:(char *)path;
- (int)samplerate;
- (int)bytesPerSample;
- (int)channels;
- (int)decodeToBuffer:(int *)buffer frames:(int)count;
- (void)closeFile;
- (int64_t)seekToFrame:(int64_t)count;
- (int64_t)totalFrames;
- (int)isFloat;
- (BOOL)error;
- (id)metadata;
@end

@protocol CTDBXLDDecoderCenterMethods
- (id)preferredDecoderForFile:(NSString *)file;
@end

/* XLDOutput / XLDOutputTask: an encoder and one encoding job. */
@protocol CTDBXLDOutputMethods
+ (NSString *)pluginName;
- (id)createTaskForOutput NS_RETURNS_RETAINED;
- (id)createTaskForOutputWithConfigurations:(NSDictionary *)cfg NS_RETURNS_RETAINED;
- (NSString *)extensionStr;
@end

@protocol CTDBXLDTrackMethods
- (void)setSeconds:(int)sec;
- (void)setDesiredFileName:(NSString *)str;
- (void)setMetadata:(NSMutableDictionary *)data;
@end

@protocol CTDBXLDConverterTaskMethods
- (id)initWithQueue:(id)queue;
- (void)setIndex:(int64_t)idx;
- (void)setTotalFrame:(int64_t)frame;
- (void)setDecoderClass:(Class)dec;
- (void)setInputPath:(NSString *)path;
- (void)setOutputDir:(NSString *)path;
- (void)setProcessOfExistingFiles:(int)value;
- (void)setTagWritable:(BOOL)flag;
- (void)setEmbedImages:(BOOL)flag;
- (void)setTrack:(id)track;
- (void)stopConvert:(id)sender;
@end

@protocol CTDBXLDQueueMethods
- (void)addTask:(id)task;
@end

@protocol CTDBXLDControllerMethods
- (void)setOutputForTask:(id)task;
@end

/* XLD's decoder center, or nil if this XLD does not have one we can use. */
id <CTDBXLDDecoderCenterMethods> CTDBXLDDecoderCenter(void);

/* Reads an instance variable or accessor of an XLD object by name; nil if absent. */
id CTDBXLDValue(id object, NSString *key);
