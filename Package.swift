// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "Crow",
    platforms: [.macOS(.v13)],
    products: [.library(name: "CrowCore", targets: ["CrowCore"]), .executable(name: "Crow", targets: ["CrowApp"])],
    dependencies: [
        .package(url: "https://github.com/jpsim/Yams.git", from: "5.1.3"),
        .package(url: "https://github.com/migueldeicaza/SwiftTerm.git", exact: "1.10.0")
    ],
    targets: [
        .target(name: "CrowCore", dependencies: ["Yams"]),
        .executableTarget(name: "CrowApp", dependencies: ["CrowCore", .product(name: "SwiftTerm", package: "SwiftTerm")], resources: [.process("Resources")]),
        .testTarget(name: "CrowCoreTests", dependencies: ["CrowCore", "CrowApp"])
    ]
)
