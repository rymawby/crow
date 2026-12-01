// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "Crow",
    platforms: [.macOS(.v13)],
    products: [.library(name: "CrowCore", targets: ["CrowCore"]), .executable(name: "Crow", targets: ["CrowApp"])],
    dependencies: [.package(url: "https://github.com/jpsim/Yams.git", from: "5.1.3")],
    targets: [
        .target(name: "CrowCore", dependencies: ["Yams"]),
        .executableTarget(name: "CrowApp", dependencies: ["CrowCore"], resources: [.process("Resources")]),
        .testTarget(name: "CrowCoreTests", dependencies: ["CrowCore", "CrowApp"])
    ]
)
