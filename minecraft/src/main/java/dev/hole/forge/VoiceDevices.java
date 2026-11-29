package dev.hole.forge;

import com.google.gson.*;
import java.util.*;

/** Local device choices; an empty ID always follows the system default. */
public record VoiceDevices(List<Device> inputs,List<Device> outputs) {
    public record Device(String id,String name) {}
    public static final Device DEFAULT=new Device("","系统默认");
    public VoiceDevices {inputs=selectable(inputs);outputs=selectable(outputs);}
    private static List<Device> selectable(List<Device> devices){
        Map<String,Integer> counts=new HashMap<>();
        for(Device device:devices)counts.merge(device.id(),1,Integer::sum);
        List<Device> result=new ArrayList<>();result.add(DEFAULT);
        // Neither backend can open an ambiguous ID, so keep it out of the cycle.
        for(Device device:devices)if(!device.id().isEmpty() && counts.get(device.id())==1)result.add(device);
        return List.copyOf(result);
    }
    public static VoiceDevices defaults(){return new VoiceDevices(List.of(DEFAULT),List.of(DEFAULT));}
    static VoiceDevices fromJson(JsonObject json){return new VoiceDevices(parse(json.getAsJsonArray("inputs")),parse(json.getAsJsonArray("outputs")));}
    private static List<Device> parse(JsonArray array){
        List<Device> devices=new ArrayList<>();devices.add(DEFAULT);
        for(JsonElement element:array){JsonObject item=element.getAsJsonObject();devices.add(new Device(item.get("id").getAsString(),item.get("name").getAsString()));}
        return devices;
    }
    public static String name(List<Device> devices,String id){return devices.stream().filter(d->d.id().equals(id)).map(Device::name).findFirst().orElse("已选设备不可用，请刷新或重新选择");}
    public static String next(List<Device> devices,String id){
        for(int i=0;i<devices.size();i++)if(devices.get(i).id().equals(id))return devices.get((i+1)%devices.size()).id();
        return "";
    }
}
