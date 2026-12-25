plugins {
    base
    id("dev.sayaya.gwt") version "2.4.0" apply false
}

val modules = mapOf(
    "nerv-bridge" to "Bridge", "ui-components" to "Components", "shell-ui" to "Shell",
    "inbox-ui" to "Inbox", "cases-ui" to "Cases", "seats-ui" to "Seats",
    "releases-ui" to "Releases", "hub-ui" to "Hub", "agents-ui" to "Agents",
    "cost-ui" to "Cost", "settings-ui" to "Settings"
)
val screenProjects = modules.keys.filter { it.endsWith("-ui") }
val catalog = extensions.getByType<VersionCatalogsExtension>().named("libs")
subprojects {
    apply(plugin = "dev.sayaya.gwt")
    dependencies {
        add("compileOnly", "org.gwtproject:gwt-user:2.13.1")
        add("implementation", catalog.findLibrary("elemento-core").get())
        add("implementation", catalog.findLibrary("rx").get())
        add("testImplementation", catalog.findLibrary("junit-jupiter").get())
        add("testRuntimeOnly", catalog.findLibrary("junit-platform-launcher").get())
        if (name != "nerv-bridge") add("implementation", project(":nerv-bridge"))
        if (name in screenProjects) add("implementation", project(":ui-components"))
    }
    tasks.withType<Test>().configureEach {
        useJUnitPlatform()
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
// I18N (handbook 방식): 모든 모듈의 src/main/i18n/language.<locale>.json을 병합해 build/i18n에 출력.
// 로케일 간 키 집합이 다르거나 같은 키가 모듈마다 다른 값이면 빌드를 실패시킨다(번역 누락 방지).
val i18nDirs = subprojects.map { it.file("src/main/i18n") }
val mergeI18n = tasks.register("mergeI18n") {
    val langFile = Regex("language\\.([a-z]{2})\\.json")
    val sources = i18nDirs.filter { it.isDirectory }.flatMap { d -> d.listFiles()!!.filter { langFile.matches(it.name) } }.sortedBy { it.path }
    inputs.files(sources)
    val outDir = layout.buildDirectory.dir("i18n")
    outputs.dir(outDir)
    doLast {
        val byLocale = sortedMapOf<String, java.util.TreeMap<String, String>>()
        sources.forEach { f ->
            val locale = langFile.matchEntire(f.name)!!.groupValues[1]
            @Suppress("UNCHECKED_CAST")
            val map = groovy.json.JsonSlurper().parse(f) as Map<String, Any>
            val target = byLocale.getOrPut(locale) { java.util.TreeMap() }
            map.forEach { (k, v) ->
                val prev = target[k]
                if (prev != null && prev != v.toString()) throw GradleException("i18n key '$k' redefined differently in $f")
                target[k] = v.toString()
            }
        }
        val keySets = byLocale.mapValues { it.value.keys.toSet() }
        val all = keySets.values.flatten().toSet()
        keySets.forEach { (loc, keys) ->
            val missing = all - keys
            if (missing.isNotEmpty()) throw GradleException("i18n locale '$loc' is missing keys: ${missing.sorted()}")
        }
        val out = outDir.get().asFile
        out.deleteRecursively(); out.mkdirs()
        byLocale.forEach { (loc, m) -> java.io.File(out, "language.$loc.json").writeText(groovy.json.JsonOutput.toJson(m) + "\n", Charsets.UTF_8) }
    }
}
val assembleShellAssets = tasks.register<Exec>("assembleShellAssets") {
    group = "build"
    description = "Assemble shell-ui console.js and console.css from modular js/*.js and css/*.css sources"
    workingDir = projectDir
    inputs.files(fileTree("shell-ui/src/main/webapp") { include("js/*.js", "css/*.css") })
    inputs.file("shell-ui/assemble-assets.mjs")
    outputs.files("shell-ui/src/main/webapp/console.js", "shell-ui/src/main/webapp/console.css")
    commandLine("node", "shell-ui/assemble-assets.mjs")
}
val uiUnitTest = tasks.register<Exec>("uiUnitTest") {
    dependsOn(assembleShellAssets)
    group = "verification"
    description = "Run Node UI unit tests (i18n integrity, hardcoded label guard, confirm dedup, scroll chaining, dock UI guide)"
    workingDir = projectDir
    val testFiles = fileTree("test") { include("*.test.cjs") }.files.sortedBy { it.name }
    inputs.files(testFiles)
    inputs.files(fileTree("test") { include("i18n-hardcoded-baseline.json") })
    inputs.files(fileTree("shell-ui/src/main/webapp") { include("console.js", "console.css", "js/*.js", "css/*.css") })
    inputs.files(i18nDirs.filter { it.isDirectory })
    inputs.files(subprojects.map { it.file("src/main/java") }.filter { it.isDirectory })
    commandLine(listOf("node", "--test") + testFiles.map { it.relativeTo(projectDir).path })
}
tasks.named("check") {
    dependsOn(uiUnitTest)
    subprojects.forEach { dependsOn(":${it.name}:test") }
}
tasks.register<Sync>("assembleConsole") {
    dependsOn(mergeI18n, assembleShellAssets, uiUnitTest)
    from(mergeI18n) { into("i18n") }
    screenProjects.forEach { screen ->
        dependsOn(":${screen}:gwtCompile")
        from(project(":${screen}").layout.buildDirectory.dir("gwt/war")) { include("${modules.getValue(screen).lowercase()}/**") }
    }
    from("shell-ui/src/main/webapp") {
        exclude("js/**", "css/**")
    }
    into(layout.buildDirectory.dir("console"))
}
