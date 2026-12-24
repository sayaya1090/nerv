package dev.sayaya.nerv.components;

import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.rx.Subscription;

import java.util.ArrayList;
import java.util.List;

/**
 * Collects {@link Subscription}s and cleanup hooks for a screen or component so they can be
 * torn down atomically when the view re-renders or navigates away.
 */
public final class SubscriptionBag {
    private final List<Subscription> subscriptions = new ArrayList<>();
    private final List<Runnable> cleanups = new ArrayList<>();
    private boolean closed = false;

    public SubscriptionBag() {}

    /**
     * Creates a bag automatically bound to {@link Host#onPageCleanup(Host.CleanupCallback)}
     * so all registered subscriptions are unsubscribed on page navigation or re-render.
     */
    public static SubscriptionBag forCurrentPage() {
        SubscriptionBag bag = new SubscriptionBag();
        try {
            Host.onPageCleanup(bag::unsubscribe);
        } catch (Throwable ignored) {
            // Allow unit / headless usage where Host bridge is unavailable.
        }
        return bag;
    }

    public Subscription add(Subscription sub) {
        if (sub == null) return null;
        if (closed) {
            Live.stop(sub);
            return sub;
        }
        subscriptions.add(sub);
        return sub;
    }

    public SubscriptionBag add(SubscriptionBag child) {
        if (child != null && child != this) {
            addCleanup(child::unsubscribe);
        }
        return child;
    }

    public void addCleanup(Runnable cleanup) {
        if (cleanup == null) return;
        if (closed) {
            try {
                cleanup.run();
            } catch (Throwable ignored) {
            }
            return;
        }
        cleanups.add(cleanup);
    }

    public boolean isClosed() {
        return closed;
    }

    public int size() {
        return subscriptions.size() + cleanups.size();
    }

    public void unsubscribe() {
        if (closed) return;
        closed = true;
        for (Subscription sub : subscriptions) {
            Live.stop(sub);
        }
        subscriptions.clear();
        for (Runnable fn : cleanups) {
            try {
                fn.run();
            } catch (Throwable ignored) {
            }
        }
        cleanups.clear();
    }
}
