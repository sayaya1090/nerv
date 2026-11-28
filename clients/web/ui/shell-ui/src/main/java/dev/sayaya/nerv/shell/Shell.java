package dev.sayaya.nerv.shell;

import com.google.gwt.core.client.EntryPoint;
import dev.sayaya.nerv.bridge.Host;

public class Shell implements EntryPoint {
    public void onModuleLoad() { Host.start(); }
}
