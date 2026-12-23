plugins {
    id("com.android.application")
}

import java.util.Properties

android {
    namespace = "com.agenttarmac.console"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.agenttarmac.console"
        minSdk = 26
        targetSdk = 34
        versionCode = 2
        versionName = "0.2.1"
    }

    // Release signing reads android/keystore/keystore.properties (gitignored).
    // Without that file (e.g. CI without secrets) release falls back to the
    // debug key so the build still produces an installable artifact.
    val keystoreProps = Properties().apply {
        val f = rootProject.file("keystore/keystore.properties")
        if (f.exists()) f.inputStream().use { load(it) }
    }
    signingConfigs {
        if (keystoreProps.isNotEmpty()) {
            create("release") {
                storeFile = rootProject.file(keystoreProps.getProperty("storeFile"))
                storePassword = keystoreProps.getProperty("storePassword")
                keyAlias = keystoreProps.getProperty("keyAlias")
                keyPassword = keystoreProps.getProperty("keyPassword")
            }
        }
    }
    buildTypes {
        // #15: debug builds install side by side with release
        // (com.agenttarmac.console.debug) and expose the debug menu.
        debug {
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
        }
        release {
            isMinifyEnabled = false
            signingConfig = if (keystoreProps.isNotEmpty()) signingConfigs.getByName("release")
                else signingConfigs.getByName("debug")
        }
    }

    // BuildConfig.DEBUG/VERSION_NAME are used by the debug menu and log export.
    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation("com.google.zxing:core:3.4.1")
    implementation("androidx.appcompat:appcompat:1.6.1")
    implementation("androidx.core:core:1.12.0")
    implementation("androidx.activity:activity:1.8.2")
    implementation("androidx.fragment:fragment:1.6.2")
    testImplementation("junit:junit:4.13.2")
}

// 离线缓存中的 AndroidX 版本集合；锁定到已缓存版本，避免 CI/离线构建拉取缺失版本。
configurations.all {
    resolutionStrategy.eachDependency {
        if (requested.group == "androidx.annotation" && requested.name == "annotation") {
            useVersion("1.9.1")
        }
        if (requested.group == "androidx.annotation" && requested.name == "annotation-experimental") {
            useVersion("1.4.1")
        }
        if (requested.group == "androidx.lifecycle") {
            useVersion("2.7.0")
        }
        if (requested.group == "androidx.drawerlayout" && requested.name == "drawerlayout") {
            // 1.0.0 has only a POM in the offline cache (no AAR); 1.1.1 is complete.
            useVersion("1.1.1")
        }
        if (requested.group == "androidx.customview" && requested.name == "customview") {
            useVersion("1.1.0")
        }
        if (requested.group == "org.jetbrains.kotlin" && requested.name == "kotlin-stdlib") {
            useVersion("1.9.24")
        }
        if (requested.group == "org.jetbrains.kotlin"
            && (requested.name == "kotlin-stdlib-jdk7" || requested.name == "kotlin-stdlib-jdk8")) {
            useVersion("1.9.20")
        }
        if (requested.group == "org.jetbrains.kotlinx" && requested.name.startsWith("kotlinx-coroutines")) {
            useVersion("1.7.3")
        }
    }
}
