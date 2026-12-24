package dev.sayaya.nerv.shell;

import com.google.gwt.core.client.EntryPoint;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.Subject;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;
import jsinterop.annotations.JsFunction;
import jsinterop.base.Js;
import jsinterop.base.JsPropertyMap;

/**
 * Shell module entrypoint implementing the {@code magi/clients/web/ui/shell-ui} {@code RailElement} two-attribute
 * drawer state machine ({@code body[nav="open"]} for width + {@code body[nav-wide]} after 250ms for {@code expanded}
 * shape so {@code md-navigation-rail}'s spring measures the settled drawer width without jumping).
 */
public class Shell implements EntryPoint {
    @JsFunction
    public interface Action {
        void run();
    }

    private boolean drawerOpen = false;
    private boolean hovering = false;
    private boolean dismissed = false;
    private int toolCount = 0;
    private final Subject<Boolean> wideRequests$ = Subject.subject();

    @Override
    public void onModuleLoad() {
        wideRequests$
                .switchMap(wide -> Observable.timer(250).map(ignored -> wide))
                .subscribe(wide -> {
                    if (Boolean.TRUE.equals(wide)) DomGlobal.document.body.setAttribute("nav-wide", "");
                    else DomGlobal.document.body.removeAttribute("nav-wide");
                    setExpanded(Boolean.TRUE.equals(wide));
                });
        bindRail();
        Host.start();
    }

    private void bindRail() {
        HTMLElement rail = byId("rail");
        HTMLElement scrim = byId("scrim");
        HTMLElement menuBtn = byId("railMenu");
        if (rail != null) {
            applyModes(rail);
            rail.addEventListener("mouseenter", evt -> {
                if (!hovering) {
                    hovering = true;
                    applyModes(rail);
                }
            });
            rail.addEventListener("mouseleave", evt -> {
                if (hovering) {
                    hovering = false;
                    applyModes(rail);
                }
            });
        }
        if (menuBtn != null) {
            menuBtn.addEventListener("click", evt -> toggle());
        }
        if (scrim != null) {
            scrim.addEventListener("click", evt -> close());
        }
        DomGlobal.document.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Escape".equals(ke.key) && drawerOpen) {
                close();
            }
        });

        JsPropertyMap<Object> api = JsPropertyMap.of();
        api.set("toggle", (Action) this::toggle);
        api.set("close", (Action) this::close);
        api.set("syncExpanded", (Action) this::syncExpanded);
        Js.asPropertyMap(DomGlobal.window).set("__nervRail", api);
    }

    private void applyModes(HTMLElement rail) {
        if (rail == null) return;
        rail.setAttribute("menu", RailModes.word(RailModes.menu(drawerOpen, toolCount, dismissed)));
        rail.setAttribute("tool", RailModes.word(RailModes.tool(drawerOpen, toolCount, hovering, dismissed)));
    }

    private void toggle() {
        if ("open".equals(DomGlobal.document.body.getAttribute("nav"))) {
            close();
            return;
        }
        drawerOpen = true;
        dismissed = false;
        DomGlobal.document.body.setAttribute("nav", "open");
        HTMLElement menuBtn = byId("railMenu");
        if (menuBtn != null) menuBtn.setAttribute("aria-expanded", "true");
        applyModes(byId("rail"));
        shapeAfterWidth(true);
    }

    private void close() {
        if (!drawerOpen && !"open".equals(DomGlobal.document.body.getAttribute("nav"))) return;
        drawerOpen = false;
        DomGlobal.document.body.removeAttribute("nav");
        HTMLElement menuBtn = byId("railMenu");
        if (menuBtn != null) menuBtn.setAttribute("aria-expanded", "false");
        applyModes(byId("rail"));
        shapeAfterWidth(false);
    }

    private void shapeAfterWidth(boolean wide) {
        wideRequests$.next(wide);
    }

    private void syncExpanded() {
        boolean wide = DomGlobal.document.body.hasAttribute("nav-wide");
        setExpanded(wide);
    }

    private void setExpanded(boolean on) {
        HTMLElement railNav = byId("railNav");
        if (railNav != null) {
            Js.asPropertyMap(railNav).set("expanded", on);
        }
        HTMLElement railFoot = byId("railFoot");
        if (railFoot != null) {
            NodeList<Element> footItems = railFoot.querySelectorAll("md-navigation-rail-item");
            for (int i = 0; i < footItems.getLength(); i++) {
                Js.asPropertyMap(footItems.getAt(i)).set("expanded", on);
            }
        }
    }

    private static HTMLElement byId(String id) {
        return Js.uncheckedCast(DomGlobal.document.getElementById(id));
    }
}
