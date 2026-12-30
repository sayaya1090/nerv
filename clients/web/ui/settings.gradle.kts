pluginManagement { repositories { mavenCentral(); gradlePluginPortal() } }
dependencyResolutionManagement { repositories { mavenCentral() } }
rootProject.name = "nerv-console"
include("nerv-bridge", "ui-components", "shell-ui")
if (!providers.gradleProperty("shellOnly").isPresent) include("inbox-ui", "cases-ui", "seats-ui", "releases-ui", "hub-ui", "agents-ui", "cost-ui", "settings-ui")
