package dev.sayaya.nerv.bridge;

import jsinterop.annotations.JsFunction;
import jsinterop.annotations.JsPackage;
import jsinterop.annotations.JsType;

@JsType(isNative = true, namespace = JsPackage.GLOBAL, name = "NervConsole")
public final class Host {
    @JsFunction public interface Renderer { void render(String json, String detail); }
    @JsFunction public interface TokenCallback { void accept(String token); }
    @JsFunction public interface JsonCallback { void accept(String json); }
    @JsFunction public interface InvalidationCallback { void onInvalidated(String cardKey); }
    public static native void register(String screen, Renderer renderer);
    public static native void start();
    public static native void go(String path);
    public static native void goBack();
    public static native void switchZone(String targetZone);
    public static native boolean canManage();
    public static native String currentZone();
    public static native String getLang();
    public static native void setLang(String lang);
    public static native String getTheme();
    public static native void toggleTheme();
    public static native void syncPreferenceControls();
    public static native void inspectEvidence(String caseId, String decisionId, TokenCallback onToken);
    public static native void onEvidenceInvalidated(InvalidationCallback onInvalidated);
    public static native void resolve(String caseId, String decisionId, String option, String label, String snapshot, String evidenceToken);
    public static native void prune(String seatId, String seatZone, String entryId, String label);
    public static native void deployRelease(String releaseId, String label);
    public static native void rollbackRelease(String releaseId, String label);
    public static native void exportRetro(String caseId, String label);
    public static native void publishCaseReport(String caseId, String provider, String target);
    public static native void publishReleaseDoc(String releaseId, String provider, String target);
    public static native void createCase(String caseId, String goal, String zone, String extRef, int maxMinutes, double maxCostUsd);
    public static native void attachCaseDoc(String caseId, String provider, String decisionId, String source, String docPathOrPage);
    public static native void runSchedulerJob(String job);
    public static native void saveSettings(String settingsJson);
    public static native void runDoctor(JsonCallback onResult);
    public static native void ask(String caseId, String decisionId, String targetSeat, String question);
}
