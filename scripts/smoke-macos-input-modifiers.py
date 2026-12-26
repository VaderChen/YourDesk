#!/usr/bin/env python3
"""建立實際 CGEvent 並攔截 Post；驗證旗標與捲動距離，不注入使用者桌面。"""
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
preamble = (ROOT / 'internal/input/input_darwin.go').read_text().split('/*', 1)[1].split('*/', 1)[0]
preamble = '\n'.join(line for line in preamble.splitlines() if not line.startswith('#cgo'))
headers = '''
#import <Cocoa/Cocoa.h>
#include <ApplicationServices/ApplicationServices.h>
#include <IOKit/hidsystem/IOHIDLib.h>
#include <IOKit/hidsystem/IOHIDParameter.h>
#include <assert.h>
static CGEventFlags postedFlags;
static CGEventType postedType;
static int posts;
static NSEvent *postedEvent;
// 事件另帶左右鍵的裝置位元；組合鍵只比對種類，放開時則必須全部清除。
static CGEventFlags held(void) { return postedFlags&(kCGEventFlagMaskShift|kCGEventFlagMaskControl|kCGEventFlagMaskAlternate|kCGEventFlagMaskCommand); }
static void capturePost(CGEventTapLocation tap, CGEventRef event) {
    postedFlags=CGEventGetFlags(event);postedType=CGEventGetType(event);posts++;
    postedEvent=[NSEvent eventWithCGEvent:event];
}
#define CGEventPost capturePost
'''
main = '''
@interface YDFlipped : NSView @end
@implementation YDFlipped -(BOOL)isFlipped { return YES; } @end
// 離屏視窗中的捲動檢視；事件直接交給檢視，不經過系統事件佇列。
static double scrolled(double perTick,int ticks,int pixels) {
    NSScrollView *view=[[NSScrollView alloc] initWithFrame:NSMakeRect(0,0,300,600)];
    view.hasVerticalScroller=YES;view.documentView=[[YDFlipped alloc] initWithFrame:NSMakeRect(0,0,300,60000)];
    NSWindow *window=[[NSWindow alloc] initWithContentRect:NSMakeRect(-20000,-20000,300,600) styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
    window.releasedWhenClosed=NO;[window.contentView addSubview:view];
    [view.contentView scrollToPoint:NSMakePoint(0,20000)];
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:.05]]; // 先完成排版，否則第一個事件不會移動
    for(int i=0;i<ticks;i++){yd_wheel(0,perTick,pixels);[view scrollWheel:postedEvent];[NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:.016]];}
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:.5]];
    return view.contentView.bounds.origin.y-20000;
}
static void checkScroll(void) {
    [NSApplication sharedApplication];[NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
    yd_wheel(4,-7,1);
    assert(postedEvent.hasPreciseScrollingDeltas && postedEvent.scrollingDeltaY==-7 && postedEvent.scrollingDeltaX==4);
    yd_wheel(0,-3,0);
    assert(!postedEvent.hasPreciseScrollingDeltas && postedEvent.scrollingDeltaY==-3 && postedEvent.scrollingDeltaX==0);
    yd_wheel(0,.1,0);
    assert(!postedEvent.hasPreciseScrollingDeltas && fabs(postedEvent.scrollingDeltaY-.1)<.001);
    double slow=scrolled(-3,60,1),fast=scrolled(-50,30,1),fraction=scrolled(-.3,60,0);
    printf("每次 3 像素捲動 60 次：%.0f；每次 50 像素捲動 30 次：%.0f；每次 0.3 行捲動 60 次：%.0f\\n",slow,fast,fraction);
    assert(fabs(slow-180)<=2 && fabs(fast-1500)<=2 && fraction>0);
}
int main(void) { @autoreleasepool {
 const int codes[]={56,59,58,55};
 const CGEventFlags flags[]={kCGEventFlagMaskShift,kCGEventFlagMaskControl,kCGEventFlagMaskAlternate,kCGEventFlagMaskCommand};
 for(int i=0;i<4;i++) {
    yd_raw_key(codes[i],1,1ULL<<i,0,0,0);
    yd_mouse_button(10,10,1,1);assert(held()==flags[i]);
    yd_mouse_move(11,11);assert(postedType==kCGEventLeftMouseDragged && held()==flags[i]);
    yd_wheel(0,1,0);assert(postedType==kCGEventScrollWheel && held()==flags[i]);
    yd_mouse_button(11,11,1,0);assert(held()==flags[i]);
    yd_raw_key(codes[i],0,0,0,0,0);
    yd_mouse_move(12,12);assert(postedFlags==0);
    yd_key(codes[i],1);
    yd_mouse_button(12,12,2,1);assert(held()==flags[i]);
    yd_mouse_button(12,12,2,0);
    yd_key(codes[i],0);yd_mouse_move(12,12);assert(postedFlags==0);
 }
 yd_key(56,1);yd_key(59,1);
 yd_mouse_button(12,12,3,1);assert(held()==(kCGEventFlagMaskShift|kCGEventFlagMaskControl));
 yd_key(56,0);yd_mouse_move(13,13);assert(held()==kCGEventFlagMaskControl);
 yd_mouse_button(13,13,3,0);yd_key(59,0);yd_wheel(0,1,0);assert(postedFlags==0);
 yd_raw_key(83,1,1,0,1,0);yd_mouse_move(14,14);assert(held()==kCGEventFlagMaskShift);
 yd_raw_key(83,0,0,0,1,0);yd_mouse_move(14,14);assert(postedFlags==0);
 assert(posts>40);
 checkScroll();
 puts("PASS 原始／備援修飾鍵、左右中鍵、拖曳、滾輪、捲動距離與釋放；未向桌面注入事件");
 return 0;
} }
'''
with tempfile.TemporaryDirectory(prefix='yourdesk-input-smoke-') as temp:
    source=Path(temp)/'smoke.m'
    source.write_text(headers+preamble+'\n'+(ROOT/'internal/input/mouse_darwin.m').read_text()+'\n'+main)
    executable=Path(temp)/'smoke'
    subprocess.run(['clang','-fobjc-arc',str(source),'-o',str(executable),'-framework','Cocoa','-framework','ApplicationServices','-framework','IOKit'],check=True)
    subprocess.run([str(executable)],check=True)
