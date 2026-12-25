package dev.sayaya.nerv.components;

import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
import java.util.function.Consumer;

/**
 * Pure-Java reactive state cell with BehaviorSubject semantics (holds latest value,
 * immediately emits on subscribe, notifies subscribers on distinct updates).
 *
 * <p>Unlike JsInterop-backed {@code dev.sayaya.rx.subject.BehaviorSubject}, {@code StateValue}
 * has zero GWT/JS runtime dependencies so screen {@code *Store} classes can be compiled
 * by GWT and unit-tested directly on the JVM with JUnit 5.
 */
public final class StateValue<T> {
    private T current;
    private final List<Consumer<T>> listeners = new ArrayList<>();

    private StateValue(T initial) {
        this.current = initial;
    }

    public static <T> StateValue<T> of(T initial) {
        return new StateValue<>(initial);
    }

    public T get() {
        return current;
    }

    public void next(T value) {
        if (Objects.equals(current, value)) return;
        current = value;
        emit(value);
    }

    public void emitForce(T value) {
        current = value;
        emit(value);
    }

    public Runnable subscribe(Consumer<T> listener) {
        if (listener == null) return () -> {};
        listeners.add(listener);
        listener.accept(current);
        return () -> listeners.remove(listener);
    }

    public int subscriberCount() {
        return listeners.size();
    }

    private void emit(T value) {
        List<Consumer<T>> snapshot = new ArrayList<>(listeners);
        for (Consumer<T> listener : snapshot) {
            listener.accept(value);
        }
    }
}
