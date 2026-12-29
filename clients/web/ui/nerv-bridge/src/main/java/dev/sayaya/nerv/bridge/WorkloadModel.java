package dev.sayaya.nerv.bridge;

import jsinterop.annotations.JsPackage;
import jsinterop.annotations.JsType;

/**
 * CASE-NERV-1251: JsInterop bridge to the single-source-of-truth Companion Workload domain model
 * (defined in shell-ui js/15b-companion-workload-model.js).
 */
@JsType(isNative = true, namespace = JsPackage.GLOBAL, name = "NervWorkloadModel")
public final class WorkloadModel {
    public static native String scopeKey(String zone, String workspace);
    public static native String normalizeOutputSnippet(String raw);
    public static native String compactIsoStamp(String iso);
    public static native String cardModeByFields(String colKey, String status, String kind);
    public static native String deduplicateBucketsJson(String workloadJson);
    public static native String sortSeatIdsJson(String seatIdsJson, String customOrderJson);
    public static native String cellSignatureJson(String itemsJson);
    private WorkloadModel() {}
}
