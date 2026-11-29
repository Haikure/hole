package dev.hole.forge.android;

import org.junit.Test;
import static org.junit.Assert.*;

public class CaptureRouteTest {
    private static boolean frame(CaptureRoute route,int before,int after,int bufferBytes){
        route.begin(before);route.observe(after);return route.accept(1920,bufferBytes);
    }
    @Test public void defaultMicrophoneFrameCannotPassWhenPreferredRouteArrivesDuringRead(){
        CaptureRoute route=new CaptureRoute(7);
        assertFalse(frame(route,3,7,3840));
        assertFalse(frame(route,7,7,3840));
        assertFalse(frame(route,7,7,3840));
        assertTrue(frame(route,7,7,3840));
    }
    @Test public void firstMatchingFrameStillDrainsPreviouslyBufferedAudio(){
        CaptureRoute route=new CaptureRoute(7);
        assertFalse(frame(route,7,7,2880));
        assertFalse(frame(route,7,7,2880));
        assertTrue(frame(route,7,7,2880));
    }
    @Test public void routeLossDuringPartialReadRestartsDrainWithCurrentBufferSize(){
        CaptureRoute route=new CaptureRoute(7);
        assertFalse(frame(route,7,7,1920));
        assertTrue(frame(route,7,7,1920));
        route.begin(7);route.observe(-1);route.observe(7);
        assertFalse(route.accept(1920,5760));
        for(int i=0;i<3;i++)assertFalse(frame(route,7,7,5760));
        assertTrue(frame(route,7,7,5760));
        assertFalse(frame(route,7,3,1920));
        assertFalse(frame(route,7,7,1920));
        assertTrue(frame(route,7,7,1920));
    }
}
