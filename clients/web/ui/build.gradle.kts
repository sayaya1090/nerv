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
// I18N (handbook 방식 + CASE-NERV-1288 기능별 지연 로딩 분리):
// 로케일 간 키 집합 검증 및 중복 충돌 검사는 전체 모듈을 대상으로 유지하되,
// 초기 로딩용 build/i18n/language.<locale>.json에는 코어(shell-ui + ui-components)만 담고
// 각 화면 기능 모듈(*-ui) 번역은 build/i18n/packages/<feature>/i18n.<locale>.json으로 분리 출력한다.
val i18nDirs = subprojects.map { it.file("src/main/i18n") }
val coreI18nProjects = setOf("shell-ui", "ui-components")
val mergeI18n = tasks.register("mergeI18n") {
    val langFile = Regex("language\\.([a-z]{2})\\.json")
    val sources = i18nDirs.filter { it.isDirectory }.flatMap { d -> d.listFiles()!!.filter { langFile.matches(it.name) } }.sortedBy { it.path }
    inputs.files(sources)
    val outDir = layout.buildDirectory.dir("i18n")
    outputs.dir(outDir)
    doLast {
        val byLocale = sortedMapOf<String, java.util.TreeMap<String, String>>()
        val coreByLocale = sortedMapOf<String, java.util.TreeMap<String, String>>()
        val featureByLocale = sortedMapOf<String, java.util.TreeMap<String, java.util.TreeMap<String, String>>>()
        sources.forEach { f ->
            val locale = langFile.matchEntire(f.name)!!.groupValues[1]
            val projectName = f.parentFile.parentFile.parentFile.parentFile.name
            @Suppress("UNCHECKED_CAST")
            val map = groovy.json.JsonSlurper().parse(f) as Map<String, Any>
            val target = byLocale.getOrPut(locale) { java.util.TreeMap() }
            val coreTarget = if (projectName in coreI18nProjects) coreByLocale.getOrPut(locale) { java.util.TreeMap() } else null
            val featureId = if (projectName !in coreI18nProjects && projectName.endsWith("-ui")) projectName.removeSuffix("-ui") else null
            val featTarget = if (featureId != null) {
                featureByLocale.getOrPut(featureId) { java.util.TreeMap() }.getOrPut(locale) { java.util.TreeMap() }
            } else null
            map.forEach { (k, v) ->
                val str = v.toString()
                val prev = target[k]
                if (prev != null && prev != str) throw GradleException("i18n key '$k' redefined differently in $f")
                target[k] = str
                if (coreTarget != null) coreTarget[k] = str
                if (featTarget != null) featTarget[k] = str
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
        coreByLocale.forEach { (loc, m) ->
            java.io.File(out, "language.$loc.json").writeText(groovy.json.JsonOutput.toJson(m) + "\n", Charsets.UTF_8)
        }
        featureByLocale.forEach { (featureId, localeMap) ->
            val featDir = java.io.File(out, "packages/$featureId")
            featDir.mkdirs()
            localeMap.forEach { (loc, m) ->
                java.io.File(featDir, "i18n.$loc.json").writeText(groovy.json.JsonOutput.toJson(m) + "\n", Charsets.UTF_8)
            }
        }
    }
}
val assembleShellAssets = tasks.register<Exec>("assembleShellAssets") {
    group = "build"
    description = "Assemble shell-ui console.js, console.css, and per-feature lazy packages"
    workingDir = projectDir
    inputs.files(fileTree("shell-ui/src/main/webapp") { include("js/*.js", "css/*.css") })
    inputs.file("shell-ui/assemble-assets.mjs")
    outputs.files("shell-ui/src/main/webapp/console.js", "shell-ui/src/main/webapp/console.css")
    outputs.dir("shell-ui/src/main/webapp/packages")
    commandLine("node", "shell-ui/assemble-assets.mjs")
}
val uiUnitTest = tasks.register<Exec>("uiUnitTest") {
    dependsOn(assembleShellAssets)
    group = "verification"
    description = "Run Node UI unit tests (i18n integrity, hardcoded label guard, confirm dedup, scroll chaining, dock UI guide)"
    workingDir = projectDir
    // Only the ci workflow runs demo/ci-smoke.py and the isolation matrix after assembly.
    // Keep all tests in standalone builds, including offline recovery drills.
    val deferred = if (project.hasProperty("ciPostBuildChecks") && System.getenv("GITHUB_WORKFLOW") == "ci") {
        val manifest = file("test/ci-browser-files.txt")
        inputs.file(manifest)
        manifest.readLines().toSet() + "optional-feature-packages.test.cjs"
    } else emptySet()
    val testFiles = fileTree("test") { include("*.test.*") }.files
        .filterNot { it.name in deferred }.sortedBy { it.name }
    check(testFiles.isNotEmpty()) { "No UI tests matched test/*.test.*" }
    inputs.files(testFiles)
    inputs.file("test/drill-chromium.cjs")
    inputs.files(fileTree("test") { include("i18n-hardcoded-baseline.json") })
    inputs.files(fileTree("shell-ui/src/main/webapp") { include("console.js", "console.css", "js/*.js", "css/*.css", "packages/**") })
    inputs.files(i18nDirs.filter { it.isDirectory })
    inputs.files(subprojects.map { it.file("src/main/java") }.filter { it.isDirectory })
    commandLine(listOf("node", "--test") + testFiles.map { it.relativeTo(projectDir).path })
}
tasks.named("check") {
    dependsOn(uiUnitTest)
}
tasks.register<Sync>("assembleConsole") {
    dependsOn(mergeI18n, assembleShellAssets, uiUnitTest)
    from(mergeI18n) {
        include("language.*.json")
        into("i18n")
    }
    from(mergeI18n) {
        include("packages/**")
    }
    screenProjects.forEach { screen ->
        dependsOn(":${screen}:gwtCompile")
        from(project(":${screen}").layout.buildDirectory.dir("gwt/war")) { include("${modules.getValue(screen).lowercase()}/**") }
    }
    from("shell-ui/src/main/webapp") {
        exclude("js/**", "css/**")
    }
    into(layout.buildDirectory.dir("console"))
}
