package dev.hole.forge;

import org.junit.Test;
import static org.junit.Assert.*;

public class WorldVoiceTest {
    @Test public void explicitMicrophoneAndPushToTalkGateCaptureAndStopFlushes()throws Exception {
        class Audio implements VoiceAudio {
            boolean capture,closed;public void capture(boolean value){capture=value;}public byte[] read(){return capture?new byte[1920]:new byte[0];}public void write(byte[] pcm){}public void close(){closed=true;capture=false;}
        }
        class Core implements CoreClient {
            int sent;boolean muted,stopped;
            public com.google.gson.JsonObject invoke(String op,com.google.gson.JsonObject input){return new com.google.gson.JsonObject();}
            public void startAudio(){}public void stopAudio(){stopped=true;}public void muteAudio(boolean value){muted=value;}public void pushAudio(long seq,byte[] pcm){assertFalse(muted);sent++;}public void close(){}
        }
        Audio audio=new Audio();Core core=new Core();
        try(WorldVoice voice=new WorldVoice((c,i,o)->audio,false)){
            voice.start(core);voice.tick();assertFalse(audio.capture);assertTrue(core.muted);assertEquals(0,core.sent);
            voice.mode(WorldVoice.Mode.PUSH_TO_TALK);voice.tick();assertEquals(0,core.sent);
            voice.pressed(true);voice.tick();assertTrue(audio.capture);assertEquals(1,core.sent);
            voice.pressed(false);voice.tick();assertFalse(audio.capture);assertTrue(core.muted);assertEquals(1,core.sent);
            voice.mode(WorldVoice.Mode.OPEN);voice.tick();assertEquals(2,core.sent);
            voice.stop();voice.tick();assertTrue(audio.closed);assertTrue(core.stopped);assertFalse(voice.transmitting());assertEquals(2,core.sent);
        }
    }
    private static final class TestAudio implements VoiceAudio {
        boolean capturing,closed;
        public void capture(boolean value){capturing=value;}
        public byte[] read(){return capturing?new byte[1920]:new byte[0];}
        public void write(byte[] pcm){}
        public void close(){closed=true;capturing=false;}
    }
    private static final class TestCore implements CoreClient {
        boolean muted;int starts,stops,sent;
        public com.google.gson.JsonObject invoke(String op,com.google.gson.JsonObject input){return new com.google.gson.JsonObject();}
        public void startAudio(){starts++;}public void stopAudio(){stops++;}
        public void muteAudio(boolean value){muted=value;}
        public void pushAudio(long sequence,byte[] pcm){assertFalse(muted);sent++;}
        public void close(){}
    }
    @Test public void switchingDevicesReleasesOldAudioAndPreservesModeAndVolume()throws Exception {
        var opened=new java.util.ArrayList<TestAudio>();var choices=new java.util.ArrayList<String>();TestCore core=new TestCore();
        try(WorldVoice voice=new WorldVoice((c,i,o)->{
            assertTrue(core.muted);
            if(!opened.isEmpty())assertTrue(opened.get(opened.size()-1).closed);
            choices.add(i+"/"+o);TestAudio audio=new TestAudio();opened.add(audio);return audio;
        },false)){
            voice.start(core,"mic1","speaker1");voice.volume(120);voice.tick();
            voice.reopen("mic2","speaker2");voice.tick();assertFalse(opened.get(1).capturing);assertEquals(0,core.sent);
            voice.mode(WorldVoice.Mode.OPEN);voice.tick();assertTrue(opened.get(1).capturing);
            voice.reopen("mic3","");assertTrue(core.muted);voice.tick();assertTrue(opened.get(2).capturing);
            assertEquals(WorldVoice.Mode.OPEN,voice.mode());assertEquals(120,voice.volume());
            voice.mode(WorldVoice.Mode.PUSH_TO_TALK);voice.pressed(true);voice.tick();
            voice.reopen("","");voice.tick();assertFalse(opened.get(3).capturing);assertFalse(voice.transmitting());
            assertEquals(WorldVoice.Mode.PUSH_TO_TALK,voice.mode());
            assertEquals(java.util.List.of("mic1/speaker1","mic2/speaker2","mic3/","/"),choices);
            assertEquals(1,core.starts);assertEquals(0,core.stops);
        }
        assertTrue(opened.get(3).closed);assertEquals(1,core.stops);
    }
    @Test public void failedSwitchStopsCaptureAndCanBeRetriedWithoutAutoUnmuting()throws Exception {
        TestAudio first=new TestAudio();TestCore core=new TestCore();
        try(WorldVoice voice=new WorldVoice((c,i,o)->{if(o.equals("missing"))throw new IllegalStateException("设备已断开");return first;},false)){
            voice.start(core);voice.mode(WorldVoice.Mode.OPEN);voice.tick();
            try{voice.reopen("","missing");fail("accepted missing output");}catch(IllegalStateException expected){}
            assertTrue(first.closed);assertTrue(core.muted);assertEquals(1,core.stops);assertFalse(voice.active());
            assertTrue(voice.error().contains("设备已断开"));assertEquals(WorldVoice.Mode.LISTEN,voice.mode());
            voice.reopen("","");assertEquals("",voice.error());assertFalse(voice.active());
            voice.start(core);voice.tick();assertFalse(first.capturing);
        }
    }
    @Test public void microphoneDefaultsOffAndNeverTransmitsOutsideSession(){
        try(WorldVoice voice=new WorldVoice()){
            assertEquals(WorldVoice.Mode.LISTEN,voice.mode());assertFalse(voice.transmitting());
            voice.mode(WorldVoice.Mode.OPEN);assertFalse(voice.transmitting());
            voice.mode(WorldVoice.Mode.PUSH_TO_TALK);voice.pressed(true);assertFalse(voice.transmitting());
            voice.stop();assertEquals(WorldVoice.Mode.LISTEN,voice.mode());assertFalse(voice.transmitting());
        }
    }
    @Test public void volumeClampsPCMWithoutOverflow(){
        byte[] pcm={(byte)0xff,0x7f,0,(byte)0x80};WorldVoice.scale(pcm,150);
        assertArrayEquals(new byte[]{(byte)0xff,0x7f,0,(byte)0x80},pcm);
        WorldVoice.scale(pcm,0);assertArrayEquals(new byte[4],pcm);
    }
}
