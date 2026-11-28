package dev.sayaya.nerv.bridge;

import jsinterop.annotations.JsFunction;
import jsinterop.annotations.JsPackage;
import jsinterop.annotations.JsType;

@JsType(isNative = true, namespace = JsPackage.GLOBAL, name = "NervConsole")
public final class Host {
    @JsFunction public interface Renderer { void render(String json, String detail); }
    @JsFunction public interface TokenCallback { void accept(String token); }
    @JsFunction public interface InvalidationCallback { void onInvalidated(String cardKey); }
    public static native void register(String screen, Renderer renderer);
    public static native void start();
    public static native void go(String path);
    public static native void inspectEvidence(String caseId, String decisionId, TokenCallback onToken);
    public static native void onEvidenceInvalidated(InvalidationCallback onInvalidated);
    public static native void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken);
    public static native void prune(String seatId, String seatZone, String entryId, String label);
    public static native void deployRelease(String releaseId, String label);
    public static native void rollbackRelease(String releaseId, String label);
    public static native void exportRetro(String caseId, String label);
    public static native void ask(String caseId, String decisionId, String targetSeat, String question);
}
