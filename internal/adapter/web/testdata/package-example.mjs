export function activate(registry, feature) {
  const id = feature.ui_extension_ids[0];
  const path = feature.package.route;
  registry.registerPlugin({
    id, extension_points: feature.extension_points,
    route: {path}, menu: {id, title: "Example", path, injectIfMissing: true}
  });
  return () => registry.unregisterPlugin(id);
}
