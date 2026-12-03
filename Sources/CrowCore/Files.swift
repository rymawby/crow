import Foundation
import CryptoKit
import Darwin

public enum FileError: Error, LocalizedError {
    case changed, invalidUTF8, largeFile, bookmarkUnavailable
    public var errorDescription: String? {
        switch self { case .changed: return "The file changed on disk. Compare and reconcile before saving."; case .invalidUTF8: return "The file is not valid UTF-8."; case .largeFile: return "This file exceeds 5 MB. Confirm before loading."; case .bookmarkUnavailable: return "The saved file reference could not be resolved. Locate the file to restore access." }
    }
}

public struct FileSnapshot: Sendable {
    public let text: String
    public let revision: Data
    public init(data: Data) throws {
        guard let text = String(data: data, encoding: .utf8) else { throw FileError.invalidUTF8 }
        self.text = text
        self.revision = Data(SHA256.hash(data: data))
    }
}

public enum FileRepository {
    public static func equivalentEditorText(_ first: String, _ second: String) -> Bool {
        func normalize(_ value: String) -> String { value.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n") }
        return normalize(first) == normalize(second)
    }
    public static func sameFile(_ first: URL, _ second: URL) -> Bool {
        let a = first.resolvingSymlinksInPath().standardizedFileURL
        let b = second.resolvingSymlinksInPath().standardizedFileURL
        if a == b { return true }
        guard let aID = (try? a.resourceValues(forKeys: [.fileResourceIdentifierKey]).fileResourceIdentifier) as? NSObject,
              let bID = (try? b.resourceValues(forKeys: [.fileResourceIdentifierKey]).fileResourceIdentifier) as? NSObject else { return false }
        return aID == bID
    }
    public static func preservingLineEndings(_ draft: String, baseline: String) -> String {
        func split(_ text: String) -> (lines: [String], endings: [String]) {
            var lines: [String] = [], endings: [String] = [], line = ""
            for character in text {
                let value = String(character)
                if value == "\r\n" || value == "\n" || value == "\r" {
                    lines.append(line); endings.append(value); line = ""
                } else { line.append(character) }
            }
            lines.append(line)
            return (lines, endings)
        }
        let original = split(baseline), edited = split(draft)
        guard !original.endings.isEmpty, !edited.endings.isEmpty else { return draft }
        let counts = Dictionary(original.endings.map { ($0, 1) }, uniquingKeysWith: +)
        let preferred = original.endings.first(where: { counts[$0] == counts.values.max() }) ?? "\n"
        // Most files use one convention; avoid a potentially expensive line diff
        // when every edited line can use that same convention.
        if counts.count == 1 {
            return edited.lines.enumerated().map { index, line in
                line + (index < edited.endings.count ? preferred : "")
            }.joined()
        }
        let changes = edited.lines.difference(from: original.lines)
        var removed = Set<Int>(), inserted = Set<Int>()
        for change in changes {
            switch change {
            case .remove(let offset, _, _): removed.insert(offset)
            case .insert(let offset, _, _): inserted.insert(offset)
            }
        }
        var oldIndex = 0, output = ""
        for index in edited.lines.indices {
            while removed.contains(oldIndex) { oldIndex += 1 }
            output += edited.lines[index]
            if index < edited.endings.count {
                let ending = !inserted.contains(index) && original.endings.indices.contains(oldIndex) ? original.endings[oldIndex] : preferred
                output += ending
            }
            if !inserted.contains(index) { oldIndex += 1 }
        }
        return output
    }
    private static func rawRead(_ url: URL) throws -> FileSnapshot { try FileSnapshot(data: Data(contentsOf: url)) }
    public static func read(_ url: URL) throws -> FileSnapshot {
        var coordinationError: NSError?
        var result: Result<FileSnapshot, Error>?
        NSFileCoordinator().coordinate(readingItemAt: url, options: [], error: &coordinationError) { coordinatedURL in
            result = Result { try rawRead(coordinatedURL) }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw CocoaError(.fileReadUnknown) }
        return try result.get()
    }
    /// Atomically creates a new UTF-8 file, creating missing parent folders.
    /// Returns false without touching the existing file when the destination
    /// already exists.
    public static func create(text: String, at url: URL) throws -> Bool {
        var coordinationError: NSError?
        var result: Result<Bool, Error>?
        NSFileCoordinator().coordinate(writingItemAt: url, options: .forReplacing, error: &coordinationError) { coordinatedURL in
            result = Result {
                try FileManager.default.createDirectory(at: coordinatedURL.deletingLastPathComponent(), withIntermediateDirectories: true)
                let descriptor = Darwin.open(coordinatedURL.path, O_WRONLY | O_CREAT | O_EXCL, S_IRUSR | S_IWUSR | S_IRGRP | S_IROTH)
                if descriptor < 0 {
                    if errno == EEXIST { return false }
                    throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
                }
                let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
                do {
                    try handle.write(contentsOf: Data(text.utf8))
                    try handle.synchronize()
                    try handle.close()
                    return true
                } catch {
                    try? handle.close()
                    try? FileManager.default.removeItem(at: coordinatedURL)
                    throw error
                }
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw CocoaError(.fileWriteUnknown) }
        return try result.get()
    }

    public static func save(_ text: String, to url: URL, expected: Data) throws -> FileSnapshot {
        var coordinationError: NSError?
        var result: Result<FileSnapshot, Error>?
        NSFileCoordinator().coordinate(writingItemAt: url, options: .forReplacing, error: &coordinationError) { coordinatedURL in
            result = Result {
                let current = try rawRead(coordinatedURL)
                guard current.revision == expected else { throw FileError.changed }
                let data = Data(text.utf8)
                try data.write(to: coordinatedURL, options: .atomic)
                return try FileSnapshot(data: data)
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw CocoaError(.fileWriteUnknown) }
        return try result.get()
    }
}
