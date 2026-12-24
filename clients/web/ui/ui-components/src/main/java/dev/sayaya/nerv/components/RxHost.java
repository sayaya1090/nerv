package dev.sayaya.nerv.components;

import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.Subject;

import java.util.function.Consumer;

/**
 * Cold {@link Observable} adapters over callback-based {@link Host} bridge calls.
 * Because each observable is deferred per subscription and completes after emitting once,
 * composing it with {@code switchMap} or {@link SubscriptionBag} automatically drops stale
 * responses when the user types faster or navigates away.
 */
public final class RxHost {
    private RxHost() {}

    public static Observable<String> fromJsonCallback(Consumer<Host.JsonCallback> invoker) {
        return Observable.defer(() -> {
            Subject<String> out = Subject.subject();
            try {
                invoker.accept(json -> {
                    out.next(json == null ? "" : json);
                    out.complete();
                });
            } catch (Throwable ignored) {
                out.complete();
            }
            return out.asObservable();
        });
    }

    public static Observable<String> loadPeers() {
        return fromJsonCallback(Host::loadPeers);
    }

    public static Observable<String> runDoctor() {
        return fromJsonCallback(Host::runDoctor);
    }

    public static Observable<String> searchSeatSessions(String seatId, String query) {
        return fromJsonCallback(cb -> Host.searchSeatSessions(seatId, query, cb));
    }

    public static Observable<String> createPeerInvite(String bodyJson) {
        return fromJsonCallback(cb -> Host.createPeerInvite(bodyJson, cb));
    }

    public static Observable<String> registerPeerInvite(String bodyJson) {
        return fromJsonCallback(cb -> Host.registerPeerInvite(bodyJson, cb));
    }

    public static Observable<String> updatePeerPublish(String peerId, String bodyJson) {
        return fromJsonCallback(cb -> Host.updatePeerPublish(peerId, bodyJson, cb));
    }

    public static Observable<String> deletePeer(String peerId) {
        return fromJsonCallback(cb -> Host.deletePeer(peerId, cb));
    }

    public static Observable<String> loadClusterUpgrade() {
        return fromJsonCallback(Host::loadClusterUpgrade);
    }

    public static Observable<String> loadOrgImpact(String workspaceId, int days) {
        return fromJsonCallback(cb -> Host.loadOrgImpact(workspaceId, days, cb));
    }

    public static Observable<String> loadConnectorCI() {
        return fromJsonCallback(Host::loadConnectorCI);
    }

    public static Observable<String> loadSeatSessionTranscript(String seatId, String sessionId) {
        return fromJsonCallback(cb -> Host.loadSeatSessionTranscript(seatId, sessionId, cb));
    }

    public static Observable<String> inspectSeatFolder(String path) {
        return Observable.defer(() -> {
            Subject<String> out = Subject.subject();
            try {
                Host.inspectSeatFolder(path, label -> {
                    out.next(label == null ? "" : label);
                    out.complete();
                });
            } catch (Throwable ignored) {
                out.complete();
            }
            return out.asObservable();
        });
    }

    public static Observable<String> inspectEvidence(String caseId, String decisionId) {
        return Observable.defer(() -> {
            Subject<String> out = Subject.subject();
            try {
                Host.inspectEvidence(caseId, decisionId, token -> {
                    out.next(token == null ? "" : token);
                    out.complete();
                });
            } catch (Throwable ignored) {
                out.complete();
            }
            return out.asObservable();
        });
    }
}
