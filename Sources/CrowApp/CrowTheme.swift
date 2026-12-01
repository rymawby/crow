import SwiftUI

/// Approved Prism styling primitives. Requires macOS 13 or later.
public enum CrowTheme {
    public enum Palette {
        public static let deepWater = Color(red: 23/255, green: 45/255, blue: 67/255)
        public static let slateGlass = Color(red: 48/255, green: 73/255, blue: 95/255)
        public static let paper = Color(red: 237/255, green: 245/255, blue: 250/255)
        public static let secondary = Color(red: 186/255, green: 203/255, blue: 215/255)
        public static let seafoam = Color(red: 169/255, green: 222/255, blue: 211/255)
        public static let violet = Color(red: 210/255, green: 198/255, blue: 237/255)
        public static let amber = Color(red: 245/255, green: 212/255, blue: 154/255)
        public static let focusInk = Color(red: 32/255, green: 57/255, blue: 74/255)
        public static let focusSecondary = Color(red: 69/255, green: 96/255, blue: 116/255)
        public static let focusSurface = Color(red: 223/255, green: 234/255, blue: 243/255)
    }
    public enum Space {
        public static let xSmall: CGFloat = 4
        public static let small: CGFloat = 8
        public static let medium: CGFloat = 12
        public static let large: CGFloat = 16
        public static let xLarge: CGFloat = 24
        public static let xxLarge: CGFloat = 32
    }
    public enum Radius {
        public static let card: CGFloat = 16
        public static let control: CGFloat = 8
        public static let window: CGFloat = 14
        public static let focusedCard: CGFloat = 20
    }
    public enum Layout {
        public static let columnWidth: CGFloat = 264
        public static let sidebarWidth: CGFloat = 184
        public static let columnGap: CGFloat = 16
        public static let titlebarHeight: CGFloat = 44
        public static let referenceWindowHeight: CGFloat = 720
    }
    public enum TypeScale {
        public static let body = Font.system(size: 13)
        public static let cardTitle = Font.system(size: 15, weight: .semibold)
        public static let viewTitle = Font.system(size: 25, weight: .semibold)
        public static let focusedTitle = Font.system(size: 26, weight: .semibold)
        public static let metadata = Font.system(size: 11)
        public static let lineHeight: CGFloat = 1.5
    }
    public enum Material {
        public static let cardOpacity = 0.91
        public static let neutralBorderOpacity = 0.19
        public static let sidebarOpacity = 0.4
    }
    public enum Motion {
        public static func expand(reduceMotion: Bool) -> Animation {
            .easeOut(duration: reduceMotion ? 0.08 : 0.18)
        }
        public static func dismiss(reduceMotion: Bool) -> Animation {
            .easeOut(duration: reduceMotion ? 0.08 : 0.14)
        }
    }
}

/// Use on a card container. Add the standard macOS focus treatment to its Button.
public struct CrowCardSurface: ViewModifier {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast

    public init() {}

    public func body(content: Content) -> some View {
        content
            .padding(CrowTheme.Space.large)
            .foregroundStyle(CrowTheme.Palette.paper)
            .background(
                CrowTheme.Palette.slateGlass.opacity(
                    reduceTransparency ? 1 : CrowTheme.Material.cardOpacity
                ),
                in: RoundedRectangle(cornerRadius: CrowTheme.Radius.card)
            )
            .overlay {
                RoundedRectangle(cornerRadius: CrowTheme.Radius.card)
                    .strokeBorder(.white.opacity(contrast == .increased ? 0.65 : CrowTheme.Material.neutralBorderOpacity), lineWidth: 1)
            }
    }
}

/// Template asset inherits its surrounding foreground style.
public struct CrowMark: View {
    public init() {}
    public var body: some View {
        Image("CrowMark")
            .renderingMode(.template)
            .resizable()
            .aspectRatio(contentMode: .fit)
            .accessibilityHidden(true)
    }
}
