## ADDED Requirements

### Requirement: Notifications never obscure detail-pane text or modals

Live TUI notifications SHALL render inside a dedicated non-overlapping notification strip rather than being stamped over the top-right cells of the detail pane or over open modals. The strip SHALL remain bounded to at most three live notifications, expire entries independently, sanitize terminal control bytes, and preserve required list, detail, modal, and footer controls at 50×12, 80×24, and 120×34.

#### Scenario: Live notifications do not cover detail-pane content

- **WHEN** one to three notifications are active while viewing the list and right-hand detail pane at 80×24 or 120×34
- **THEN** every line of the right-hand detail pane and footer MUST remain unobscured by notification text
- **AND** notifications MUST remain bounded to three entries and disappear when their timers expire
