package dev.hole.forge.client;

import dev.hole.forge.*;
import net.minecraft.client.gui.GuiGraphics;
import net.minecraft.client.gui.components.*;
import net.minecraft.client.gui.screens.Screen;
import net.minecraft.network.chat.Component;

final class VoiceDevicesScreen extends Screen {
    private static final String DESKTOP_REFRESH_HINT="插拔后列表未更新或设备不可用时，请重启游戏。";
    private final Screen parent;
    private final boolean android=NativeCore.android();
    private VoiceDevices devices=VoiceDevices.defaults();
    private String input,output,message="";
    private boolean loading,applying,requested;
    private int top;
    VoiceDevicesScreen(Screen parent){
        super(Component.literal("语音输入与输出"));this.parent=parent;
        HoleSettings settings=HoleMod.RUNTIME.settings();input=settings.voiceInputDevice;output=settings.voiceOutputDevice;
    }
    protected void init(){
        top=Math.max(32,height/2-90);
        choice(true,top+16);choice(false,top+54);
        Button refresh=addRenderableWidget(Button.builder(Component.literal(loading?"正在读取设备…":"刷新设备列表"),b->refresh()).bounds(width/2-140,top+82,280,20).build());
        if(!android)refresh.setTooltip(Tooltip.create(Component.literal(DESKTOP_REFRESH_HINT)));
        refresh.active=!loading && !applying;
        Button apply=addRenderableWidget(Button.builder(Component.literal(applying?"正在应用…":"保存并应用 / 重试设备"),b->apply()).bounds(width/2-140,top+108,280,20).build());
        apply.active=!loading && !applying;
        addRenderableWidget(Button.builder(Component.literal("返回"),b->onClose()).bounds(width/2-140,height-28,280,20).build());
        if(!requested){requested=true;refresh();}
    }
    private void choice(boolean capture,int y){
        String name=VoiceDevices.name(capture?devices.inputs():devices.outputs(),capture?input:output);
        Button button=addRenderableWidget(Button.builder(Component.literal(font.plainSubstrByWidth(name,256)),b->{
            if(capture)input=VoiceDevices.next(devices.inputs(),input);else output=VoiceDevices.next(devices.outputs(),output);
            message="选择后点击保存并应用";rebuildWidgets();
        }).bounds(width/2-140,y,280,20).tooltip(Tooltip.create(Component.literal(name+"（点击切换）"))).build());
        button.active=!loading && !applying;
    }
    private void refresh(){
        loading=true;message="";rebuildWidgets();
        HoleMod.RUNTIME.voiceDevices().whenComplete((value,error)->minecraft.execute(()->{
            loading=false;
            if(error==null){
                if(!android && devices.equals(value))message="设备列表未变化；若已更换设备，请重启游戏。";
                devices=value;
            }else message="读取设备失败："+reason(error);
            if(minecraft.screen==this)rebuildWidgets();
        }));
    }
    private void apply(){
        applying=true;message="";rebuildWidgets();
        HoleMod.RUNTIME.selectVoiceDevices(input,output).whenComplete((ignored,error)->minecraft.execute(()->{
            applying=false;message=error==null?"已保存；加入语音后使用所选设备":"应用失败："+reason(error);
            if(error==null && HoleMod.RUNTIME.voice.active())message="已应用所选设备";
            if(minecraft.screen==this)rebuildWidgets();
        }));
    }
    private static String reason(Throwable error){while(error.getCause()!=null)error=error.getCause();return error.getMessage()==null?"音频设备不可用":error.getMessage();}
    public void render(GuiGraphics graphics,int x,int y,float partial){
        renderBackground(graphics);super.render(graphics,x,y,partial);
        graphics.drawCenteredString(font,title,width/2,12,0xffffff);
        graphics.drawString(font,"输入来源（麦克风）",width/2-140,top+4,0xcccccc,false);
        graphics.drawString(font,"输出来源（耳机 / 扬声器）",width/2-140,top+42,0xcccccc,false);
        String note=message.isEmpty()?"点击设备名称切换；插拔设备后可刷新列表。":message;
        if(!HoleMod.RUNTIME.voice.error().isEmpty())note=HoleMod.RUNTIME.voice.error();
        lines(graphics,note,top+134,0xe0b275);
        String route=HoleMod.RUNTIME.voice.route();
        if(!android)lines(graphics,DESKTOP_REFRESH_HINT,top+158,0xcccccc);
        else if(!route.isEmpty())lines(graphics,route,top+158,0xcccccc);
    }
    private void lines(GuiGraphics graphics,String text,int y,int color){
        var lines=font.split(Component.literal(text),280);
        for(int i=0;i<Math.min(2,lines.size());i++)graphics.drawString(font,lines.get(i),width/2-140,y+i*font.lineHeight,color,false);
    }
    public boolean isPauseScreen(){return false;}
    public void onClose(){minecraft.setScreen(parent);}
}
