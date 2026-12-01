# Crow: refine the Prism design and logo

You are the design lead refining a distinctive native macOS app called Crow. Work from the two accompanying HTML studies, then create polished, reviewable visual proposals. These are starting points, not finished specifications: retain what works and improve what does not. Do not start building the production application.

## Product

Crow manages work represented by Markdown on the user's system, using a keyboard-first Kanban interface. It should feel like a thoughtfully designed Mac app, with a distinctive identity and a fast, calm daily workflow.

The user selected **Prism** from three initial directions. Prism uses translucent, glass-like cards over a deep blue, softly coloured environment. Cards need to remain readable, with accents that follow their rounded shapes. The user likes this direction and wants to refine it, not restart the visual identity.

## Your assignment

1. Design several genuinely distinct **crow logo** directions that work at small sizes in a macOS sidebar and app icon. Show them at realistic sizes, explain their differences briefly, and choose a recommended direction. Avoid a generic bird silhouette if a stronger, recognisable idea is available. The existing icon is a placeholder.
2. Refine Prism into a coherent full-window design. Show a realistic Mac-sized board with many columns, including a partially visible next column and an obvious way to navigate horizontally. Explore an effective column navigator and easy add, rename, reorder and remove controls. Show an empty column and a densely populated one.
3. Show multiple meaningful states: full board, triage, filtered view, focused card, Markdown editing, and a card handed off to another system and locked. Include short and long card titles, varying amounts of summary text, empty content, links and tags. Show visible keyboard focus and shortcuts where useful.
4. Make card origin and project easy to distinguish. Include a recognisable Slack icon on a Slack-sourced example, and show at least one other origin. Source, project, tags and lock state should not rely on colour alone. Develop a consistent visual grammar without turning cards into a collection of badges.
5. Show a focused card zooming out from the board, with the board blurred behind it. Include actions to edit Markdown and combine with another item. Show how the edit state handles unsaved changes and a file changed externally; distinguish that conflict from an intentional agent lock. A locked card should identify its owner and remain readable.
6. Explain the interaction model for animated view changes, keyboard movement, long columns, and reduced motion. Animations should reinforce the spatial relationship between views rather than delay work.

Deliver the designs as actual visual artifacts that can be compared, not just prose. Include a concise design rationale, a small token system (palette, typography, spacing and card treatments), and identify open decisions. The user is reviewing options, so make the variations visibly distinct and label them clearly. Use realistic content; avoid generic dashboard decoration and marketing copy.

## Source material and data model

- `prism-studies.html`: previous full-window studies, including focused and locked states.
- `prism-wide-board.html`: previous wide-board exploration. Its controls are illustrative and its contents and counts are partial; do not assume it is an implementation.
- If available on the machine, inspect `/Users/rymawby/Projects/Obsidian/rymawby/kanban/Pandex.md` as a real example. Treat it as read-only. It is an Obsidian Kanban-style board: headings define columns and checklist entries define cards. Entries include plain text, wiki links, aliased wiki links, embedded note sections, URLs and tags. There are empty columns, very long columns, checked items, and two separate headings named `Archive` separated by a horizontal rule. Preserve this ambiguity in your design reasoning rather than assuming all cards are separate files or that headings are unique identifiers.
- A card may summarise a separate Markdown note, or be an inline checklist entry in a board file. Make it clear what is being edited and where the underlying content lives. Some cards may refer to external sources such as Slack.
- A card can be handed to AI or another system while the underlying file is being updated. Design the locked/read-only state and the eventual return to editable work without assuming every external edit is a lock.

## Constraints and quality bar

- This is a design exercise for a macOS app, not a website or landing page. Show actual app windows and realistic content density.
- Support a potentially large number of columns; do not compress all columns until cards are illegible. Consider both horizontal navigation and independently long columns.
- Adding/removing columns should be easy, and removing a populated column must clearly account for its cards. Preserve Markdown and Obsidian compatibility in the intended interactions.
- Keep keyboard navigation first-class and visible. Ensure focus, contrast, non-colour state cues and reduced-motion alternatives are considered.
- Keep the chosen Prism atmosphere, but assess readability of glass and contrast in realistic use. Make the crow logo and card identity distinctive without distracting from work.
- Do not edit the user's vault or imply static mockups are implemented behaviour.

Before final delivery, inspect your rendered designs at full-window and smaller sizes, check long text and state clarity, and report any limitations honestly. Ask focused questions only where the design genuinely requires a product decision; otherwise make and state reasonable assumptions.
