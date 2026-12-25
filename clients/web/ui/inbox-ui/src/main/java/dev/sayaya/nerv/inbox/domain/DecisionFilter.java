package dev.sayaya.nerv.inbox.domain;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Pure-Java decision kind categorization and filtering policy for /inbox.
 */
public final class DecisionFilter {
    public static final String ALL = "all";
    public static final String CASE_PROPOSE = "case_propose";
    public static final String DEPLOY_APPROVE = "deploy_approve";
    public static final String HANDOFF = "handoff";
    public static final String PROTECTED_PATHS = "protected_paths";
    public static final String OTHER = "other";

    private DecisionFilter() {}

    public static String normalize(String filterKey) {
        if (filterKey == null) return ALL;
        String clean = filterKey.trim();
        switch (clean) {
            case CASE_PROPOSE:
            case DEPLOY_APPROVE:
            case HANDOFF:
            case PROTECTED_PATHS:
            case OTHER:
                return clean;
            default:
                return ALL;
        }
    }

    public static String categoryForKind(String kind) {
        if (kind == null) return OTHER;
        switch (kind.trim()) {
            case "case_propose":
                return CASE_PROPOSE;
            case "deploy_approve":
                return DEPLOY_APPROVE;
            case "protected_paths":
                return PROTECTED_PATHS;
            default:
                return OTHER;
        }
    }

    public static boolean matches(DecisionCardModel item, String filterKey) {
        if (item == null) return false;
        String norm = normalize(filterKey);
        if (ALL.equals(norm)) return true;
        return norm.equals(categoryForKind(item.kind()));
    }

    public static List<DecisionCardModel> filter(List<DecisionCardModel> items, String filterKey) {
        List<DecisionCardModel> out = new ArrayList<>();
        if (items == null) return out;
        for (DecisionCardModel item : items) {
            if (matches(item, filterKey)) {
                out.add(item);
            }
        }
        return out;
    }

    public static Map<String, Integer> countByCategory(List<DecisionCardModel> items, int handoffCount) {
        Map<String, Integer> counts = new LinkedHashMap<>();
        int cCase = 0, cDeploy = 0, cProt = 0, cOther = 0;
        if (items != null) {
            for (DecisionCardModel item : items) {
                if (item == null) continue;
                switch (categoryForKind(item.kind())) {
                    case CASE_PROPOSE: cCase++; break;
                    case DEPLOY_APPROVE: cDeploy++; break;
                    case PROTECTED_PATHS: cProt++; break;
                    default: cOther++; break;
                }
            }
        }
        int cHandoff = Math.max(0, handoffCount);
        counts.put(ALL, cCase + cDeploy + cProt + cOther + cHandoff);
        counts.put(CASE_PROPOSE, cCase);
        counts.put(DEPLOY_APPROVE, cDeploy);
        counts.put(HANDOFF, cHandoff);
        counts.put(PROTECTED_PATHS, cProt);
        counts.put(OTHER, cOther);
        return counts;
    }
}
