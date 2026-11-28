plugins {
    base
    id("dev.sayaya.gwt") version "2.4.0" apply false
}

val modules = mapOf(
    "nerv-bridge" to "Bridge", "ui-components" to "Components", "shell-ui" to "Shell",
    "inbox-ui" to "Inbox", "cases-ui" to "Cases", "seats-ui" to "Seats",
    "releases-ui" to "Releases", "hub-ui" to "Hub", "agents-ui" to "Agents"
)
val screenProjects = modules.keys.filter { it.endsWith("-ui") }
val catalog = extensions.getByType<VersionCatalogsExtension>().named("libs")
subprojects {
    apply(plugin = "dev.sayaya.gwt")
    dependencies {
        add("compileOnly", "org.gwtproject:gwt-user:2.13.1")
        add("implementation", catalog.findLibrary("elemento-core").get())
        add("implementation", catalog.findLibrary("rx").get())
        if (name != "nerv-bridge") add("implementation", project(":nerv-bridge"))
        if (name in screenProjects) add("implementation", project(":ui-components"))
    }
    extensions.getByName("gwt").withGroovyBuilder {
        setProperty("gwtVersion", "2.13.1")
        setProperty("sourceLevel", "auto")
        setProperty("modules", listOf("dev.sayaya.nerv." + modules.getValue(project.name)))
        "compiler" { setProperty("strict", true) }
    }
    if (name !in screenProjects) tasks.named<Jar>("jar") {
        from(project.the<SourceSetContainer>()["main"].allSource)
        duplicatesStrategy = DuplicatesStrategy.EXCLUDE
    }
}
tasks.register<Sync>("assembleConsole") {
    screenProjects.forEach { screen ->
        dependsOn(":${screen}:gwtCompile")
        from(project(":${screen}").layout.buildDirectory.dir("gwt/war")) { include("${modules.getValue(screen).lowercase()}/**") }
    }
    from("shell-ui/src/main/webapp")
    into(layout.buildDirectory.dir("console"))
}
