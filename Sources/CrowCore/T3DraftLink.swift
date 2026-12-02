import Foundation

/// Builds the URL T3 Code uses to open an unsent draft. It has no submit path.
public enum T3DraftLink {
    public enum LinkError: Error, Equatable { case empty, tooLong, invalidRepository }
    public static let maximumTextLength = 8_000

    public static func make(text: String, repository: String? = nil) throws -> URL {
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw LinkError.empty }
        guard text.utf16.count <= maximumTextLength else { throw LinkError.tooLong }
        if let repository, !isValidRepository(repository) { throw LinkError.invalidRepository }
        var components = URLComponents()
        components.scheme = "t3code"
        components.host = "new"
        var items = [URLQueryItem(name: "prompt", value: text)]
        if let repository { items.append(URLQueryItem(name: "repo", value: repository)) }
        components.queryItems = items
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return components.url!
    }

    /// T3 Code matches `repo` against `owner/name` repository identity.
    public static func isValidRepository(_ repository: String?) -> Bool {
        guard let repository else { return false }
        let pieces = repository.split(separator: "/", omittingEmptySubsequences: false)
        guard pieces.count == 2 else { return false }
        let owner = String(pieces[0]), name = String(pieces[1])
        let alphanumeric = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
        let ownerRest = alphanumeric.union(CharacterSet(charactersIn: "-"))
        let nameAllowed = ownerRest.union(CharacterSet(charactersIn: "._"))
        guard (1...39).contains(owner.count),
              let first = owner.unicodeScalars.first, alphanumeric.contains(first),
              owner.unicodeScalars.allSatisfy(ownerRest.contains) else { return false }
        guard (1...100).contains(name.count),
              name.unicodeScalars.allSatisfy(nameAllowed.contains),
              name.rangeOfCharacter(from: CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")) != nil else { return false }
        return true
    }
}
