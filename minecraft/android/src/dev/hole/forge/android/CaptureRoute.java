package dev.hole.forge.android;

/** Used only by the capture thread; a frame must stay on the selected input. */
final class CaptureRoute {
    private final int selected;
    private boolean matched,drain=true;
    private int remaining;

    CaptureRoute(int selected){this.selected=selected;}
    void begin(int actual){matched=actual==selected;}
    void observe(int actual){matched&=actual==selected;}
    boolean accept(int frameBytes,int bufferBytes){
        if(!matched){drain=true;return false;}
        // AudioRecord can still hold samples captured before the route settled.
        // Read its current capacity, which Android may enlarge on rerouting.
        if(drain){remaining=bufferBytes;drain=false;}
        if(remaining>0){remaining=Math.max(0,remaining-frameBytes);return false;}
        return true;
    }
}
