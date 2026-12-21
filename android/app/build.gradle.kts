plugins {
    id("com.android.application")
}

android {
    namespace = "com.agenttarmac.console"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.agenttarmac.console"
        minSdk = 26
        targetSdk = 34
        versionCode = 1
        versionName = "0.1.0"
    }

    buildTypes {
        release {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    implementation("com.google.zxing:core:3.4.1")
    implementation("androidx.appcompat:appcompat:1.6.1")
    implementation("androidx.core:core:1.12.0")
    implementation("androidx.activity:activity:1.8.2")
    implementation("androidx.fragment:fragment:1.6.2")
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
