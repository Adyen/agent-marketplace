<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { createClient } from './api/client'
import { closeRequestEvent, launchRequestEvent, nativeEventBridge, nativeQuit, resolveBootstrap } from './bootstrap'
import { eligible, WorkspaceController, type Row } from './controller'
import { buildSections, kindFacetOptions, readViewSettings, sectionPathsContaining, writeViewSettings, type Section, type ViewSettings } from './grouping'
import { notificationPresentation, operationDetail, operationLabel } from './feedback'
import { hasSearchTerms, highlightNameParts, rankRows, type NameSegment, type SearchMatch } from './search'
import { readStoredValue, writeStoredValue } from './storage'
import Confirmations from './Confirmations.vue'
import FirstRun from './FirstRun.vue'
import GuiIcon from './GuiIcon.vue'
import SettingsWindow, { type SettingsTab, type SourceRevealRequest } from './SettingsWindow.vue'
import Inspector from './Inspector.vue'
import MainToolbar from './MainToolbar.vue'
import ResourceActions from './ResourceActions.vue'
import ResourceInspection from './ResourceInspection.vue'
import DiagnosticsView from './DiagnosticsView.vue'
import ResourceList, { rowElementId, rowKey, sectionElementId, sectionKey } from './ResourceList.vue'
import Sidebar, { type SidebarGroup, type SidebarSource, type StatusFacet } from './Sidebar.vue'
import AddSourceModal from './AddSourceModal.vue'
import SourceBrowseHeader from './SourceBrowseHeader.vue'
import StatusBar from './StatusBar.vue'
import { releaseVersionLabel } from './release-version'
import { sourceDisplayLabel, sourceLabel } from './source-label'

type SectionView = Omit<Section, 'children'> & { collapsed: boolean; children: SectionView[] }
type VisibleEntry =
  | { key: string; kind: 'section'; elementId: string }
  | { key: string; kind: 'row'; elementId: string; row: Row }
type ViewportAnchor = { key: string; top: number }
type SearchFoldState = { query: string; groups: Record<string, boolean> }
type PendingResourceSelection = { rowId: string; selectedKey: string; operationId: number | null; nextKey: string | null; previous: VisibleEntry[] }
type ElementHost = { $el: HTMLElement } | null

const props = defineProps<{ controller?: WorkspaceController }>()

const state = shallowRef<WorkspaceController | null>(props.controller ?? null)
const selectedKey = ref<string | null>(null)
const selectionTouched = ref(false)
const viewSettings = ref<ViewSettings>(readViewSettings())
const foldedGroups = ref<Record<string, Record<string, boolean>>>({})
const temporarySearchFolds = ref<SearchFoldState>({ query: '', groups: {} })
const activeQuery = ref('')
const draftQuery = ref('')
const appliedQuery = ref('')
const searchEditing = ref(false)
const error = ref<string | null>(null)
const settingsOpen = ref(false)
const settingsTab = ref<SettingsTab>('general')
const sourceRevealRequest = ref<SourceRevealRequest | null>(null)
const addSourceOpen = ref(false)
const selectedSourceId = ref<string | null>(null)
const lastSelectedSourceLabel = ref('')
const selectedKind = ref<string | null>(null)
const selectedStatus = ref<StatusFacet | null>(null)
let sourceRevealSequence = 0
let settingsOpener: 'settings' | 'sources' = 'settings'
const setupOpen = ref(false)
const setupDismissed = ref(false)
const setupOpened = ref(false)
const inspectionOpen = ref(false)
const quitOpen = ref(false)
const mainView = ref<'resources' | 'diagnostics'>('resources')
const sidebar = ref<InstanceType<typeof Sidebar> | null>(null)
const toolbar = ref<InstanceType<typeof MainToolbar> | null>(null)
const inspector = ref<InstanceType<typeof Inspector> | null>(null)
const resourceList = ref<ElementHost>(null)

const storageKeys = {
  inspector: 'am-gui-inspector',
  sidebarWidth: 'am-gui-sidebar-width',
  inspectorWidth: 'am-gui-inspector-width',
}
const paneBounds = {
  sidebar: { default: 260, min: 200, max: 400 },
  inspector: { default: 360, min: 280, max: 560 },
}
const inspectorOverlayWidth = 1000
const viewportWidth = ref(window.innerWidth)

function clampPaneWidth(pane: 'sidebar' | 'inspector', width: number): number {
  const bounds = paneBounds[pane]
  return Math.min(bounds.max, Math.max(bounds.min, Math.round(width)))
}

function readPaneWidth(pane: 'sidebar' | 'inspector', key: string): number {
  const stored = readStoredValue(key)
  if (stored == null || stored.trim() === '') return paneBounds[pane].default
  const width = Number(stored)
  return Number.isFinite(width) ? clampPaneWidth(pane, width) : paneBounds[pane].default
}

const sidebarWidth = ref(readPaneWidth('sidebar', storageKeys.sidebarWidth))
const inspectorWidth = ref(readPaneWidth('inspector', storageKeys.inspectorWidth))
type ResizablePane = 'sidebar' | 'inspector'
type PaneDrag = { pane: ResizablePane; x: number; width: number; handle: HTMLElement }
let paneDrag: PaneDrag | null = null

function paneWidth(pane: ResizablePane): number {
  return pane === 'sidebar' ? sidebarWidth.value : inspectorWidth.value
}

function setPaneWidth(pane: ResizablePane, width: number) {
  const clamped = clampPaneWidth(pane, width)
  if (pane === 'sidebar') {
    sidebarWidth.value = clamped
    writeStoredValue(storageKeys.sidebarWidth, String(clamped))
  } else {
    inspectorWidth.value = clamped
    writeStoredValue(storageKeys.inspectorWidth, String(clamped))
  }
}

function startPaneResize(pane: ResizablePane, event: PointerEvent) {
  if (event.button !== 0) return
  event.preventDefault()
  const handle = event.currentTarget as HTMLElement
  paneDrag = { pane, x: event.clientX, width: paneWidth(pane), handle }
  if (typeof handle.setPointerCapture === 'function') {
    handle.setPointerCapture(event.pointerId)
  }
}

function movePaneResize(event: PointerEvent) {
  if (paneDrag == null) return
  const direction = paneDrag.pane === 'sidebar' ? 1 : -1
  setPaneWidth(paneDrag.pane, paneDrag.width + (event.clientX - paneDrag.x) * direction)
}

function stopPaneResize(event: PointerEvent) {
  if (paneDrag?.handle.hasPointerCapture?.(event.pointerId)) {
    paneDrag.handle.releasePointerCapture(event.pointerId)
  }
  paneDrag = null
}

function resizePaneFromKeyboard(pane: ResizablePane, event: KeyboardEvent) {
  const bounds = paneBounds[pane]
  switch (event.key) {
    case 'ArrowRight':
      setPaneWidth(pane, paneWidth(pane) + (pane === 'sidebar' ? 16 : -16))
      break
    case 'ArrowLeft':
      setPaneWidth(pane, paneWidth(pane) + (pane === 'sidebar' ? -16 : 16))
      break
    case 'Home':
      setPaneWidth(pane, bounds.min)
      break
    case 'End':
      setPaneWidth(pane, bounds.max)
      break
    default:
      return
  }
  event.preventDefault()
}

function readPanelChoice(key: string): boolean | null {
  const value = readStoredValue(key)
  return value === 'folded' ? true : value === 'open' ? false : null
}

function writePanelChoice(key: string, folded: boolean) {
  writeStoredValue(key, folded ? 'folded' : 'open')
}

const inspectorChoice = ref<boolean | null>(readPanelChoice(storageKeys.inspector))
const inspectorOverlay = computed(() => viewportWidth.value < inspectorOverlayWidth)
const inspectorFolded = computed(() => inspectorChoice.value ?? (inspectorOverlay.value || emptyState.value === 'resources'))
const inspectorOverlayOpen = computed(() => inspectorOverlay.value && !inspectorFolded.value)
const inspectorHidden = computed(() => inspectorFolded.value || mainView.value === 'diagnostics')
const shellColumns = computed(() => {
  const inspectorColumn = inspectorHidden.value || inspectorOverlay.value ? '0px 0px' : `6px ${inspectorWidth.value}px`
  return `${sidebarWidth.value}px 6px minmax(0, 1fr) ${inspectorColumn}`
})

const configuration = computed(() => state.value?.state.configuration ?? null)
const releaseNotice = computed(() => state.value?.state.releaseNotice ?? null)
const updateStatus = computed(() => state.value?.state.updateStatus ?? null)
const updateActionPending = ref(false)
const updateAttempt = ref(0)
const updateReadyAttempt = ref(0)
let updatePollTimer: number | null = null
const updateAvailable = computed(() => {
  const format = state.value?.packageFormat
  const notice = releaseNotice.value
  return (
    (format === 'macos-app' || format === 'rpm' || format === 'deb') &&
    notice != null &&
    notice.assetURL !== '' &&
    notice.checksumsURL !== ''
  )
})
const updateRunning = computed(() => ['downloading', 'verifying', 'swapping', 'handing-off'].includes(updateStatus.value?.phase ?? ''))
const updateButtonVisible = computed(
  () =>
    updateAvailable.value &&
    updateStatus.value?.phase !== 'fallback' &&
    updateStatus.value?.phase !== 'complete' &&
    updateStatus.value?.phase !== 'failed',
)
const updateButtonDisabled = computed(
  () =>
    updateRunning.value ||
    updateActionPending.value ||
    (updateReadyAttempt.value !== 0 && updateReadyAttempt.value === updateAttempt.value),
)

watch(searchEditing, (isEditing, wasEditing) => {
  if (!isEditing && wasEditing) {
    void nextTick(() => toolbar.value?.focusSearchButton())
  }
})

function openSettingsWindow(tab: SettingsTab) {
  settingsOpener = tab === 'sources' ? 'sources' : 'settings'
  settingsTab.value = tab
  settingsOpen.value = true
}

function manageSidebarSource(sourceId: string) {
  openSettingsWindow('sources')
  sourceRevealRequest.value = { sourceId, sequence: ++sourceRevealSequence }
}

function selectSidebarSource(sourceId: string) {
  const entry = sidebarSources.value.find(({ source }) => source.id === sourceId)
  selectedSourceId.value = sourceId
  if (entry != null) {
    lastSelectedSourceLabel.value = sourceDisplayLabel(entry.source, rowSourceLabels.value.get(entry.source.rowSourceId))
  }
  showResources()
}

function clearSourceFilter() {
  selectedSourceId.value = null
  lastSelectedSourceLabel.value = ''
}

function openSidebarAddSource() {
  addSourceOpen.value = true
}

function requestSidebarSourceRemoval() {
  const source = selectedSource.value
  if (source == null || !canRemoveSelectedSource.value) {
    return
  }
  openSettingsWindow('sources')
  sourceRevealRequest.value = { sourceId: source.id, sequence: ++sourceRevealSequence, remove: true }
}

watch(settingsOpen, (isOpen, wasOpen) => {
  if (!isOpen && wasOpen) {
    sourceRevealRequest.value = null
    void nextTick(() => (settingsOpener === 'sources' ? sidebar.value?.focusSources() : sidebar.value?.focusSettings()))
  }
})

watch(inspectionOpen, (isOpen, wasOpen) => {
  if (!isOpen && wasOpen) {
    void nextTick(() => inspector.value?.focusOpenResource())
  }
})

watch(setupOpen, (isOpen, wasOpen) => {
  if (isOpen) {
    setupOpened.value = true
    return
  }
  if (wasOpen) {
    void nextTick(() => {
      if (!toolbar.value?.focusSetup()) {
        sidebar.value?.focusSettings()
      }
    })
  }
})

watch(
  () => configuration.value?.firstRun,
  (firstRun) => {
    if (firstRun === true) {
      if (!setupDismissed.value && !setupOpen.value) {
        setupOpen.value = true
      }
    } else if (firstRun === false) {
      setupDismissed.value = false
      if (setupOpened.value) {
        setupOpened.value = false
        void nextTick(() => sidebar.value?.focusSettings())
      }
    }
  },
)

function requestQuit() {
  const controller = state.value
  if (controller == null) {
    nativeQuit()?.()
    return
  }
  const view = controller.state
  if (view.stage !== 'final' || view.pendingChanges > 0 || view.operation != null || view.requesting) {
    quitOpen.value = true
    return
  }
  controller.quit()
}

function clearUpdatePoll() {
  if (updatePollTimer != null) {
    window.clearTimeout(updatePollTimer)
    updatePollTimer = null
  }
}

function updateProgressLabel(phase: string | undefined): string {
  if (phase === 'verifying') return 'Checking update'
  if (phase === 'swapping') return 'Installing update'
  if (phase === 'handing-off') return 'Opening installer'
  return 'Downloading update'
}

function requestUpdateQuit(attempt: number) {
  const controller = state.value
  if (controller == null || updateReadyAttempt.value === attempt) {
    return
  }
  updateReadyAttempt.value = attempt
  controller.setQuitHandler(() => {
    controller.setQuitHandler(null)
    if (updateAttempt.value === attempt) {
      void sendUpdateAction('confirm', attempt).then(() => {
        if (state.value === controller && updateAttempt.value === attempt && controller.state.updateStatus?.phase === 'complete') {
          controller.quit()
        }
      })
    }
  })
  requestQuit()
}

function updateQuitCancelled() {
  const controller = state.value
  if (controller?.state.updateStatus?.phase === 'ready') {
    controller.setQuitHandler(null)
    updateReadyAttempt.value = 0
    void sendUpdateAction('cancel', updateAttempt.value)
  }
}

function scheduleUpdatePoll(attempt: number) {
  clearUpdatePoll()
  updatePollTimer = window.setTimeout(() => {
    updatePollTimer = null
    void sendUpdateAction('status', attempt)
  }, 400)
}

async function sendUpdateAction(action: 'start' | 'status' | 'confirm' | 'cancel', attempt: number) {
  const controller = state.value
  if (controller == null || updateAttempt.value !== attempt) {
    return
  }
  updateActionPending.value = true
  try {
    const status = await controller.update(action)
    if (state.value !== controller || updateAttempt.value !== attempt) {
      return
    }
    if (status.phase === 'ready') {
      clearUpdatePoll()
      requestUpdateQuit(attempt)
    } else if (['downloading', 'verifying', 'swapping', 'handing-off'].includes(status.phase)) {
      scheduleUpdatePoll(attempt)
    } else {
      clearUpdatePoll()
    }
  } catch {
    clearUpdatePoll()
    controller.state.updateStatus = {
      phase: 'failed',
      progress: 0,
      error: 'update request failed',
      browserURL: '',
      releasePageURL: controller.state.releaseNotice?.releasePageURL ?? '',
      savedPath: '',
      moveToApplications: false,
      restartRequired: false,
    }
  } finally {
    updateActionPending.value = false
  }
}

function startUpdate() {
  const controller = state.value
  if (controller == null || !updateAvailable.value || updateRunning.value || updateActionPending.value) {
    return
  }
  const attempt = ++updateAttempt.value
  updateReadyAttempt.value = 0
  clearUpdatePoll()
  if (controller.state.updateStatus?.phase === 'ready') {
    requestUpdateQuit(attempt)
    return
  }
  void sendUpdateAction('start', attempt)
}

function onFocus() {
  void state.value?.refresh(false)
}

function onSetupCancel() {
  setupDismissed.value = true
}

function openSearch() {
  showResources()
  if (searchEditing.value) {
    return
  }
  draftQuery.value = appliedQuery.value
  activeQuery.value = appliedQuery.value
  searchEditing.value = true
}

function updateSearch(query: string) {
  selectionTouched.value = true
  pendingResourceSelection = null
  draftQuery.value = query
  activeQuery.value = query
}

function confirmSearch() {
  selectionTouched.value = true
  pendingResourceSelection = null
  appliedQuery.value = draftQuery.value
  activeQuery.value = appliedQuery.value
  searchEditing.value = false
}

function cancelSearch() {
  selectionTouched.value = true
  pendingResourceSelection = null
  draftQuery.value = appliedQuery.value
  activeQuery.value = appliedQuery.value
  searchEditing.value = false
}

function clearSearch() {
  selectionTouched.value = true
  pendingResourceSelection = null
  appliedQuery.value = ''
  draftQuery.value = ''
  activeQuery.value = ''
  searchEditing.value = false
}

function listElement(): HTMLElement | null {
  return resourceList.value?.$el ?? null
}

function hasFocusWithin(element: unknown): boolean {
  return element instanceof HTMLElement && element.contains(document.activeElement)
}

function setInspectorFolded(folded: boolean) {
  const focusWasInside = hasFocusWithin(inspector.value?.$el)
  inspectorChoice.value = folded
  writePanelChoice(storageKeys.inspector, folded)
  if (folded && focusWasInside) {
    void nextTick(() => toolbar.value?.focusInspectorToggle())
  }
}

function toggleInspector() {
  setInspectorFolded(!inspectorFolded.value)
}

function dismissOverlays() {
  if (inspectorOverlayOpen.value) {
    setInspectorFolded(true)
  }
}

function showAll() {
  showResources()
  const list = listElement()
  if (list != null) {
    list.scrollTop = 0
  }
}

function clearResourceFilters() {
  clearSourceFilter()
  selectedKind.value = null
  selectedStatus.value = null
}

function clearFiltersFromBar() {
  clearResourceFilters()
  document.querySelector<HTMLElement>('button[aria-label="All resources"]')?.focus()
}

function showAllResources() {
  clearResourceFilters()
  showAll()
}

function toggleKindFacet(kind: string) {
  selectedKind.value = selectedKind.value === kind ? null : kind
  showResources()
}

function toggleStatusFacet(status: StatusFacet) {
  selectedStatus.value = selectedStatus.value === status ? null : status
  showResources()
}

function showSourceProblems() {
  selectedStatus.value = 'attention'
}

function selectGroup(groupID: string) {
  showResources()
  const group = sectionViews.value.find((candidate) => candidate.path === groupID)
  if (group == null) {
    return
  }
  if (group.collapsed) {
    toggleGroup(groupID)
  } else {
    selectionTouched.value = true
    pendingResourceSelection = null
    selectedKey.value = sectionKey(groupID)
  }
  void nextTick(() => {
    const element = document.getElementById(sectionElementId(groupID))
    element?.scrollIntoView({ block: 'start' })
    element?.focus({ preventScroll: true })
  })
}

const navGroups = computed<SidebarGroup[]>(() =>
  viewSettings.value.groupBy === 'kind'
    ? []
    : sectionViews.value
      .filter((section) => section.path !== 'attention')
      .map((section) => ({ id: section.path, title: section.title, count: section.count })),
)
const pendingCount = computed(() => (view.value?.rows ?? []).filter((row) => row.group === 'pending').length)
const rowSourceLabels = computed(() => {
  const labels = new Map<string, string>()
  for (const row of view.value?.rows ?? []) {
    labels.set(row.source.id, row.source.label)
  }
  return labels
})
const sidebarSources = computed<SidebarSource[]>(() => {
  const config = configuration.value
  if (config == null) {
    return []
  }
  return [
    ...config.userSources.map((source) => ({ source, organization: false })),
    ...config.organizationSources.map((source) => ({ source, organization: true })),
  ]
})

function modalIsOpen(): boolean {
  return document.querySelector('[role="dialog"]') != null
}

function isTextEntry(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false
  }
  if (target instanceof HTMLTextAreaElement || target instanceof HTMLSelectElement || target.isContentEditable) {
    return true
  }
  return target instanceof HTMLInputElement && !['checkbox', 'radio', 'button', 'submit', 'reset'].includes(target.type)
}

function onKeydown(event: KeyboardEvent) {
  if (event.defaultPrevented) {
    return
  }
  if (event.key === 'Escape') {
    if (inspectorOverlayOpen.value && !modalIsOpen()) {
      event.preventDefault()
      dismissOverlays()
    }
    return
  }
  if (modalIsOpen()) {
    return
  }
  if (event.metaKey) {
    if (event.code === 'KeyB' && event.altKey) {
      event.preventDefault()
      toggleInspector()
    } else if (event.altKey) {
      return
    } else if (event.key === 'k') {
      event.preventDefault()
      openSearch()
    } else if (event.key === ',') {
      event.preventDefault()
      openSettingsWindow('general')
    } else if (event.code === 'KeyR' && !busy.value) {
      event.preventDefault()
      void refresh()
    }
    return
  }
  if (event.ctrlKey || event.altKey || isTextEntry(event.target)) {
    return
  }
  if (event.key === '/') {
    event.preventDefault()
    openSearch()
  } else if (mainView.value === 'diagnostics') {
    return
  } else if (event.key === 'v') {
    event.preventDefault()
    toolbar.value?.openViewMenu()
  } else if (event.key === 's' && ready.value && listElement()?.contains(document.activeElement) === true) {
    event.preventDefault()
    void run('sync')
  }
}

function onResize() {
  viewportWidth.value = window.innerWidth
}

let detachLaunchRequest: (() => void) | void
let detachCloseRequest: (() => void) | void

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', onResize)
  window.addEventListener('focus', onFocus)
  detachLaunchRequest = window.runtime?.EventsOn?.(launchRequestEvent, onFocus)
  detachCloseRequest = window.runtime?.EventsOn?.(closeRequestEvent, requestQuit)
  if (state.value) {
    if (activeQuery.value !== '') {
      state.value.setDiscoveryQuery(activeQuery.value)
    }
    void state.value.loadConfiguration()
    void state.value.checkRelease()
    return
  }
  try {
    const bootstrap = await resolveBootstrap()
    const c = new WorkspaceController(
      createClient(bootstrap.url, bootstrap.credential, undefined, nativeEventBridge()),
      undefined,
      nativeQuit(),
      bootstrap.packageFormat,
    )
    state.value = c
    if (activeQuery.value !== '') {
      c.setDiscoveryQuery(activeQuery.value)
    }
    void c.loadConfiguration()
    void c.checkRelease()
    c.connect().catch(() => {
      error.value = 'Could not connect to the session'
    })
  } catch {
    error.value = 'Could not start the workspace'
  }
})

onBeforeUnmount(() => {
  updateAttempt.value++
  clearUpdatePoll()
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', onResize)
  window.removeEventListener('focus', onFocus)
  detachLaunchRequest?.()
  detachLaunchRequest = undefined
  detachCloseRequest?.()
  detachCloseRequest = undefined
  state.value?.dispose()
})

const view = computed(() => state.value?.state)
const resourceActionOpen = computed({
  get: () => view.value?.resourceAction?.dialogOpen === true,
  set: (open: boolean) => {
    if (!open) {
      state.value?.dismissResourceAction()
    }
  },
})

const selectedSource = computed(() => sidebarSources.value.find(({ source }) => source.id === selectedSourceId.value)?.source)
const selectedKindLabel = computed(() => kindFacetOptions.find((option) => option.id === selectedKind.value)?.label ?? selectedKind.value ?? '')
const selectedStatusLabel = computed(() => selectedStatus.value === 'attention'
  ? 'Needs attention'
  : selectedStatus.value === 'required'
    ? 'Required by org'
    : '')
const activeSourceLabel = computed(() => {
  const source = selectedSource.value
  if (source == null) {
    return lastSelectedSourceLabel.value
  }
  return sourceDisplayLabel(source, rowSourceLabels.value.get(source.rowSourceId)) || lastSelectedSourceLabel.value
})
const selectedRegistryLabel = computed(() => {
  const rowSourceId = selected.value?.source.id
  const entry = sidebarSources.value.find(({ source }) => rowSourceId != null && source.rowSourceId === rowSourceId)
  return entry == null ? null : sourceDisplayLabel(entry.source, rowSourceLabels.value.get(entry.source.rowSourceId))
})
const sourceRows = computed(() => {
  const rows = view.value?.rows ?? []
  const source = selectedSource.value
  if (selectedSourceId.value == null) {
    return rows
  }
  if (source == null || source.rowSourceId === '') {
    return []
  }
  return rows.filter((row) =>
    source.kind === 'marketplace'
      ? row.source.associationId === source.rowSourceId
      : row.source.id === source.rowSourceId,
  )
})
const isProblemRow = (row: Row) => row.group === 'stale' || row.group === 'broken' || row.group === 'malformed'
const sourceProblemCount = computed(() =>
  selectedSource.value == null ? 0 : sourceRows.value.filter(isProblemRow).length,
)
const statusCounts = computed(() => ({
  attention: sourceRows.value.filter(isProblemRow).length,
  required: sourceRows.value.filter((row) => row.required).length,
}))
const kindCountOptions = computed(() => kindFacetOptions.map((option) => ({
  ...option,
  count: sourceRows.value.filter((row) => row.kind === option.id).length,
})))
const canRemoveSelectedSource = computed(() => {
  const source = selectedSource.value
  const config = configuration.value
  return source != null &&
    config?.editable === true &&
    config.userSources.some((candidate) => candidate.id === source.id) &&
    !busy.value
})
const facetedRows = computed(() => sourceRows.value.filter((row) =>
  (selectedKind.value == null || row.kind === selectedKind.value) &&
  (selectedStatus.value == null || (selectedStatus.value === 'attention' ? isProblemRow(row) : row.required)),
))
const searchMatches = computed<SearchMatch[]>(() => rankRows(facetedRows.value, activeQuery.value))
const searchMatchesByID = computed(() => new Map<string, SearchMatch>(searchMatches.value.map((match) => [match.row.id, match])))
const filteredSearch = computed(() => hasSearchTerms(activeQuery.value))
const localMatchCount = computed(() => searchMatches.value.filter((match) => !match.row.discovery).length)
const emptyState = computed<'resources' | 'search' | 'source' | 'filters' | null>(() => {
  if (view.value?.stage !== 'final') {
    return null
  }
  if (filteredSearch.value) {
    return searchMatches.value.length === 0 ? 'search' : null
  }
  if (selectedKind.value != null || selectedStatus.value != null) {
    return searchMatches.value.length === 0 ? 'filters' : null
  }
  if (selectedSourceId.value != null) {
    return searchMatches.value.length === 0 ? 'source' : null
  }
  return (view.value.rows ?? []).length === 0 ? 'resources' : null
})
const discoveryFailed = computed(() =>
  view.value?.discoveryError != null ||
  (view.value?.diagnosticsDiscoveryHealth ?? []).some((health) => health.message !== '') ||
  (view.value?.discoveryQuery !== '' && (view.value?.discoveryHealth ?? []).some((health) => health.message !== '')),
)
const diagnosticsCount = computed(() => view.value?.diagnostics.length ?? 0)
const diagnosticsTone = computed<'danger' | 'warning' | 'info' | null>(() => {
  const severities = new Set((view.value?.diagnostics ?? []).map((diagnostic) => diagnostic.severity))
  if (severities.has('error')) return 'danger'
  if (severities.has('warning')) return 'warning'
  return null
})

function showDiagnostics() {
  clearResourceFilters()
  mainView.value = 'diagnostics'
}

function showResources() {
  mainView.value = 'resources'
}

function nameParts(row: Row): NameSegment[] {
  const match = searchMatchesByID.value.get(row.id)
  return highlightNameParts(row.displayName, row.searchName, match?.nameMatch === true ? match.indexes : [])
}

const foldKey = computed(() => `${viewSettings.value.groupBy}/${viewSettings.value.thenBy}`)

function isCollapsed(path: string): boolean {
  if (filteredSearch.value) {
    return temporarySearchFolds.value.query === activeQuery.value && temporarySearchFolds.value.groups[path] === true
  }
  return foldedGroups.value[foldKey.value]?.[path] === true
}

const sections = computed<Section[]>(() =>
  buildSections(searchMatches.value, view.value?.groups ?? [], viewSettings.value, filteredSearch.value),
)

const sectionViews = computed<SectionView[]>(() => {
  const toView = (section: Section): SectionView => ({
    ...section,
    collapsed: isCollapsed(section.path),
    children: section.children.map(toView),
  })
  return sections.value.map(toView)
})

const visibleEntries = computed<VisibleEntry[]>(() => {
  const entries: VisibleEntry[] = []
  const visit = (section: SectionView) => {
    entries.push({ key: sectionKey(section.path), kind: 'section', elementId: sectionElementId(section.path) })
    if (section.collapsed) {
      return
    }
    section.children.forEach(visit)
    for (const row of section.rows) {
      entries.push({ key: rowKey(row.id), kind: 'row', elementId: rowElementId(row.id), row })
    }
  }
  sectionViews.value.forEach(visit)
  return entries
})

const selected = computed(() => {
  const key = selectedKey.value
  if (key == null || !key.startsWith('row:')) {
    return null
  }
  const rowID = key.slice('row:'.length)
  return sourceRows.value.find((row) => row.id === rowID) ?? null
})
const resourceActionBusy = computed(() => {
  const action = view.value?.resourceAction
  return action != null && action.rowId === selected.value?.id && action.loading &&
    (action.action === 'install' || action.action === 'restore')
})
const runningAction = computed<'sync' | 'update' | null>(() => {
  const kind = view.value?.operation?.kind
  if (kind === 'sync' || kind === 'update') {
    return kind
  }
  return view.value?.operation == null ? view.value?.pendingAction ?? null : null
})
const progressTitle = computed(() => {
  const operation = view.value?.operation
  if (operation == null) {
    const pending = view.value?.pendingAction
    return pending == null ? '' : operationLabel(pending)
  }
  const action = view.value?.resourceAction
  if (state.value?.resourceActionSubmitting && action != null) {
    return operationLabel(operation.kind, action.action, action.displayName)
  }
  const intent = [view.value?.settlementIntent, view.value?.settledMutation]
    .find((candidate) => candidate?.operation.id === operation.id)
  return intent == null
    ? operationLabel(operation.kind)
    : operationLabel(operation.kind, intent.action, intent.displayName)
})

watch(
  () => selected.value?.id,
  (rowID) => {
    const controller = state.value
    const inspection = controller?.state.inspection
    if (inspection != null && inspection.rowId !== rowID) {
      controller?.closeInspection()
      inspectionOpen.value = false
    }
    const resourceAction = controller?.state.resourceAction
    if (resourceAction != null && resourceAction.rowId !== rowID && !controller?.resourceActionSubmitting) {
      pendingResourceSelection = null
      resourceActionFocusPending = false
      controller?.cancelResourceAction()
    }
  },
)

watch(
  () => state.value?.state.inspection,
  (inspection) => {
    if (inspection == null && inspectionOpen.value) {
      inspectionOpen.value = false
    }
  },
)

function nextSelectionKey(currentKey: string | null, previous: VisibleEntry[], next: VisibleEntry[]): string | null {
  const nextKeys = new Set(next.map((entry) => entry.key))
  if (currentKey == null) {
    return next.find((entry) => entry.kind === 'row')?.key ?? null
  }
  if (nextKeys.has(currentKey)) {
    return currentKey
  }

  const previousIndex = previous.findIndex((entry) => entry.key === currentKey)
  if (previousIndex >= 0) {
    const rowSelection = currentKey.startsWith('row:')
    for (let index = previousIndex + 1; index < previous.length; index++) {
      const candidate = previous[index]
      if (nextKeys.has(candidate.key) && (!rowSelection || candidate.kind === 'row')) {
        return candidate.key
      }
    }
    for (let index = previousIndex - 1; index >= 0; index--) {
      const candidate = previous[index]
      if (nextKeys.has(candidate.key) && (!rowSelection || candidate.kind === 'row')) {
        return candidate.key
      }
    }
  }
  return next.find((entry) => entry.kind === 'row')?.key ?? next[0]?.key ?? null
}

function nextRowAfterDisabled(rowId: string, previous: VisibleEntry[], next: VisibleEntry[]): string | null {
  const disabledKey = rowKey(rowId)
  const nextKeys = new Set(next.map((entry) => entry.key))
  const previousIndex = previous.findIndex((entry) => entry.key === disabledKey)
  if (previousIndex >= 0) {
    for (let index = previousIndex + 1; index < previous.length; index++) {
      const candidate = previous[index]
      if (candidate.kind === 'row' && candidate.key !== disabledKey && nextKeys.has(candidate.key)) {
        return candidate.key
      }
    }
    for (let index = previousIndex - 1; index >= 0; index--) {
      const candidate = previous[index]
      if (candidate.kind === 'row' && candidate.key !== disabledKey && nextKeys.has(candidate.key)) {
        return candidate.key
      }
    }
  }
  return next.find((entry) => entry.kind === 'row' && entry.key !== disabledKey)?.key ?? null
}

let previousVisibleEntries: VisibleEntry[] = []
let rowReplacementEpoch = 0
let pendingResourceSelection: PendingResourceSelection | null = null
let resourceActionFocusPending = false

watch(
  visibleEntries,
  (entries) => {
    previousVisibleEntries = entries
  },
  { flush: 'post' },
)

watch(
  activeQuery,
  () => {
    temporarySearchFolds.value = { query: activeQuery.value, groups: {} }
    if (filteredSearch.value) {
      const best = searchMatches.value[0]
      selectedKey.value = best == null ? null : rowKey(best.row.id)
    } else {
      selectedKey.value = nextSelectionKey(selectedKey.value, previousVisibleEntries, visibleEntries.value)
    }
    state.value?.setDiscoveryQuery(activeQuery.value)
  },
  { flush: 'pre' },
)

watch(
  [() => view.value?.rows, () => view.value?.stage, selectedSourceId, selectedSource, selectedKind, selectedStatus],
  ([rows, stage], previous) => {
    if (rows == null || stage == null) {
      return
    }
    const entries = visibleEntries.value
    const acceptedReplacement = rows !== previous?.[0]
    const epoch = acceptedReplacement ? ++rowReplacementEpoch : rowReplacementEpoch
    const nextKey = selectionTouched.value
      ? nextSelectionKey(selectedKey.value, previousVisibleEntries, entries)
      : entries.find((entry) => entry.kind === 'row')?.key ?? null
    const settlement = view.value?.settlementIntent ?? view.value?.settledMutation
    const currentResourceAction = view.value?.resourceAction
    const pendingDisable = settlement?.selectNext
      ? { rowId: settlement.rowId, operationId: settlement.operation.id }
      : currentResourceAction?.loading &&
          (currentResourceAction.plan?.action === 'remove' || currentResourceAction.plan?.action === 'exclude')
        ? { rowId: currentResourceAction.rowId, operationId: null }
        : null
    if (
      acceptedReplacement && stage === 'final' && view.value?.operation == null && selectionTouched.value && pendingDisable != null &&
      selectedKey.value === rowKey(pendingDisable.rowId)
    ) {
      pendingResourceSelection = {
        rowId: pendingDisable.rowId,
        selectedKey: rowKey(pendingDisable.rowId),
        operationId: pendingDisable.operationId,
        nextKey: nextRowAfterDisabled(pendingDisable.rowId, previousVisibleEntries, entries),
        previous: previousVisibleEntries.slice(),
      }
    }
    let anchor: ViewportAnchor | null = null
    if (acceptedReplacement && selectionTouched.value && nextKey != null) {
      const previousEntry = previousVisibleEntries.find((entry) => entry.key === nextKey)
      const root = listElement()
      const element = previousEntry == null ? null : document.getElementById(previousEntry.elementId)
      if (root != null && element != null) {
        anchor = {
          key: nextKey,
          top: element.getBoundingClientRect().top - root.getBoundingClientRect().top,
        }
      }
    }
    selectedKey.value = nextKey
    if (!acceptedReplacement) {
      return
    }
    const capturedKey = nextKey
    const selectionWasTouched = selectionTouched.value
    void nextTick(() => {
      if (epoch !== rowReplacementEpoch || selectedKey.value !== capturedKey || (!selectionWasTouched && selectionTouched.value)) {
        return
      }
      const root = listElement()
      if (root == null) {
        return
      }
      if (!selectionWasTouched) {
        root.scrollTop = 0
        return
      }
      if (anchor == null) {
        return
      }
      const entry = visibleEntries.value.find((candidate) => candidate.key === anchor?.key)
      const element = entry == null ? null : document.getElementById(entry.elementId)
      if (element == null) {
        return
      }
      const top = element.getBoundingClientRect().top - root.getBoundingClientRect().top
      root.scrollTop += top - anchor.top
    })
  },
  { flush: 'pre' },
)

function select(row: Row) {
  selectionTouched.value = true
  pendingResourceSelection = null
  const key = rowKey(row.id)
  if (selectedKey.value === key) {
    return
  }
  selectedKey.value = key
  state.value?.browse(row)
}

async function selectPrerequisiteRow(rowID: string) {
  const row = view.value?.rows.find((candidate) => candidate.id === rowID)
  if (row == null) {
    return
  }
  if (!searchMatchesByID.value.has(rowID)) {
    clearResourceFilters()
    clearSearch()
    await nextTick()
  }
  const paths = sectionPathsContaining(sections.value, rowID)
  if (paths.length === 0) {
    return
  }
  const temporary = filteredSearch.value
  const groups = temporary
    ? temporarySearchFolds.value.query === activeQuery.value
      ? temporarySearchFolds.value.groups
      : {}
    : foldedGroups.value[foldKey.value] ?? {}
  if (paths.some((path) => groups[path] === true)) {
    const nextGroups = { ...groups }
    paths.forEach((path) => { nextGroups[path] = false })
    if (temporary) {
      temporarySearchFolds.value = { query: activeQuery.value, groups: nextGroups }
    } else {
      foldedGroups.value = { ...foldedGroups.value, [foldKey.value]: nextGroups }
    }
  }
  await nextTick()
  select(row)
  if (inspectorOverlayOpen.value) {
    setInspectorFolded(true)
  }
  await nextTick()
  const element = document.getElementById(rowElementId(row.id))
  element?.focus({ preventScroll: true })
  element?.scrollIntoView?.({ block: 'nearest' })
}

function selectFromClick(row: Row) {
  select(row)
  setInspectorFolded(false)
}

function openInspection(row: Row) {
  const controller = state.value
  if (controller == null || (!row.inspectable && !row.installedFiles)) {
    return
  }
  controller.openInspection(row.id)
  if (controller.state.inspection != null) {
    inspectionOpen.value = true
  }
}

function resourceActionLabel(action: Row['resourceAction']): string {
  switch (action) {
    case 'install':
      return 'Install resource'
    case 'remove':
      return 'Uninstall resource'
    case 'exclude':
      return 'Exclude resource'
    case 'restore':
      return 'Restore resource'
    default:
      return 'Action'
  }
}

function activateRow(row: Row) {
  select(row)
  if (row.inspectable || row.installedFiles) {
    openInspection(row)
  }
}

function toggleGroup(path: string) {
  selectionTouched.value = true
  pendingResourceSelection = null
  if (filteredSearch.value) {
    const groups = temporarySearchFolds.value.query === activeQuery.value
      ? temporarySearchFolds.value.groups
      : {}
    temporarySearchFolds.value = {
      query: activeQuery.value,
      groups: { ...groups, [path]: groups[path] !== true },
    }
  } else {
    const combination = foldedGroups.value[foldKey.value] ?? {}
    foldedGroups.value = {
      ...foldedGroups.value,
      [foldKey.value]: { ...combination, [path]: combination[path] !== true },
    }
  }
  selectedKey.value = sectionKey(path)
}

function selectionAfterRegrouping(key: string | null, entries: VisibleEntry[]): string | null {
  const visible = new Set(entries.map((entry) => entry.key))
  if (key != null && visible.has(key)) {
    return key
  }
  if (key != null && key.startsWith('row:')) {
    const enclosing = sectionPathsContaining(sections.value, key.slice('row:'.length)).map((path) => sectionKey(path))
    const deepest = enclosing.reverse().find((candidate) => visible.has(candidate))
    if (deepest != null) {
      return deepest
    }
  }
  return entries[0]?.key ?? null
}

function applyView(next: ViewSettings) {
  const current = viewSettings.value
  if (current.groupBy === next.groupBy && current.thenBy === next.thenBy) {
    return
  }
  selectionTouched.value = true
  pendingResourceSelection = null
  viewSettings.value = next
  writeViewSettings(next)
  temporarySearchFolds.value = { query: activeQuery.value, groups: {} }
  const entries = visibleEntries.value
  const previousKey = selectedKey.value
  selectedKey.value = selectionAfterRegrouping(previousKey, entries)
  const selectedEntry = entries.find((entry) => entry.key === selectedKey.value)
  if (selectedKey.value !== previousKey && selectedEntry?.kind === 'row') {
    state.value?.browse(selectedEntry.row)
  }
}

async function moveSelection(direction: 1 | -1) {
  selectionTouched.value = true
  pendingResourceSelection = null
  const entries = visibleEntries.value
  if (entries.length === 0) {
    return
  }
  const index = entries.findIndex((entry) => entry.key === selectedKey.value)
  const nextIndex = index === -1 ? (direction > 0 ? 0 : entries.length - 1) : Math.min(entries.length - 1, Math.max(0, index + direction))
  const next = entries[nextIndex]
  const changed = selectedKey.value !== next.key
  selectedKey.value = next.key
  if (changed && next.kind === 'row') {
    state.value?.browse(next.row)
  }
  if (changed) {
    await nextTick()
    const element = document.getElementById(next.elementId)
    element?.focus()
    if (element != null && typeof element.scrollIntoView === 'function') {
      element.scrollIntoView({ block: 'nearest' })
    }
  }
}

const busy = computed(() => view.value == null || view.value.operation != null || view.value.requesting)
const ready = computed(() => view.value != null && eligible(view.value))
const hasConfiguredSources = computed(
  () => configuration.value == null || configuration.value.userSources.length + configuration.value.organizationSources.length > 0,
)

function openResourceAction(row: Row) {
  selectionTouched.value = true
  resourceActionFocusPending = true
  pendingResourceSelection = null
  state.value?.openResourceAction(row.id)
}

function tryRestoreResourceActionFocus() {
  if (
    !resourceActionFocusPending || resourceActionOpen.value || state.value?.resourceActionSubmitting ||
    view.value?.operation != null || view.value?.requesting || view.value?.settlementIntent != null || view.value?.settledMutation != null
  ) {
    return
  }
  void nextTick(() => {
    if (
      !resourceActionFocusPending || resourceActionOpen.value || state.value?.resourceActionSubmitting ||
      view.value?.operation != null || view.value?.requesting || view.value?.settlementIntent != null || view.value?.settledMutation != null
    ) {
      return
    }
    if (!inspector.value?.focusResourceAction() && selected.value != null) {
      document.getElementById(rowElementId(selected.value.id))?.focus()
    }
    resourceActionFocusPending = false
  })
}

watch(
  resourceActionOpen,
  (isOpen, wasOpen) => {
    if (!isOpen && wasOpen) {
      const current = view.value
      if (current?.operation == null && current?.settlementIntent == null && current?.settledMutation == null) {
        pendingResourceSelection = null
      }
      tryRestoreResourceActionFocus()
    }
  },
)

watch(
  () => view.value?.settlementIntent,
  (intent, previous) => {
    if (intent != null && pendingResourceSelection?.rowId === intent.rowId) {
      pendingResourceSelection = { ...pendingResourceSelection, operationId: intent.operation.id }
    } else if (intent == null && previous != null && view.value?.settledMutation?.operation.id !== previous.operation.id) {
      if (pendingResourceSelection?.rowId === previous.rowId && pendingResourceSelection.operationId === previous.operation.id) {
        pendingResourceSelection = null
      }
    }
  },
)

watch(
  () => view.value?.settledMutation,
  (settled) => {
    if (settled == null) {
      return
    }
    const pending = pendingResourceSelection
    const settledRow = view.value?.rows.find((row) => row.id === settled.rowId)
    const disabled = settledRow == null || !settledRow.checked
    if (
      settled.selectNext && disabled && pending != null && pending.rowId === settled.rowId &&
      (pending.operationId == null || pending.operationId === settled.operation.id) && selectedKey.value === pending.selectedKey
    ) {
      const visibleKeys = new Set(visibleEntries.value.map((entry) => entry.key))
      const target = pending.nextKey != null && visibleKeys.has(pending.nextKey)
        ? pending.nextKey
        : nextRowAfterDisabled(pending.rowId, pending.previous, visibleEntries.value)
      selectedKey.value = target
    }
    if (pending?.rowId === settled.rowId && (pending.operationId == null || pending.operationId === settled.operation.id)) {
      pendingResourceSelection = null
    }
    state.value?.consumeSettledMutation(settled.operation.id)
    tryRestoreResourceActionFocus()
  },
  { flush: 'post' },
)

watch(
  [() => view.value?.operation, () => view.value?.settlementIntent, () => view.value?.settledMutation, ready],
  () => tryRestoreResourceActionFocus(),
)

async function refresh() {
  await state.value?.refresh()
}

async function run(action: 'sync' | 'update') {
  await state.value?.runAction(action)
}
</script>

<template>
  <div
    class="workspace gui-shell"
    :style="{
      gridTemplateColumns: shellColumns,
      '--gui-inspector-width': `${inspectorWidth}px`,
    }"
  >
    <Sidebar
      ref="sidebar"
      :groups="navGroups"
      :kind-options="kindCountOptions"
      :status-counts="statusCounts"
      :selected-kind="selectedKind"
      :selected-status="selectedStatus"
      :main-view="mainView"
      :diagnostics-count="diagnosticsCount"
      :diagnostics-tone="diagnosticsTone"
      :sources="sidebarSources"
      :row-source-labels="rowSourceLabels"
      :harnesses="view?.harnesses ?? []"
      :targets-loading="view == null || (view.harnesses.length === 0 && view.stage !== 'inventory' && view.stage !== 'final')"
      @all-resources="showAllResources"
      @toggle-kind="toggleKindFacet"
      @toggle-status="toggleStatusFacet"
      @show-diagnostics="showDiagnostics"
      @select-group="selectGroup"
      @open-sources="openSidebarAddSource"
      @select-source="selectSidebarSource"
      @manage-source="manageSidebarSource"
      @open-settings="openSettingsWindow('general')"
      @quit="requestQuit"
    />

    <div
      class="gui-pane-resize gui-pane-resize--sidebar"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      :aria-valuenow="sidebarWidth"
      :aria-valuemin="paneBounds.sidebar.min"
      :aria-valuemax="paneBounds.sidebar.max"
      tabindex="0"
      @keydown="resizePaneFromKeyboard('sidebar', $event)"
      @pointerdown="startPaneResize('sidebar', $event)"
      @pointermove="movePaneResize"
      @pointerup="stopPaneResize"
      @pointercancel="stopPaneResize"
    />

    <div class="workspace__main gui-main">
      <MainToolbar
        ref="toolbar"
        :inspector-folded="inspectorFolded"
        :search-editing="searchEditing"
        :draft-query="draftQuery"
        :active-query="activeQuery"
        :applied-query="appliedQuery"
        :local-match-count="localMatchCount"
        :ready="ready && hasConfiguredSources"
        :running-action="runningAction"
        :pending-count="pendingCount"
        :available-updates="view?.availableUpdates ?? 0"
        :show-setup="configuration?.firstRun === true && !setupOpen"
        :view-settings="viewSettings"
        :title="mainView === 'diagnostics' ? 'Diagnostics' : 'Resources'"
        @toggle-inspector="toggleInspector"
        @open-search="openSearch"
        @search-input="updateSearch"
        @confirm-search="confirmSearch"
        @cancel-search="cancelSearch"
        @clear-search="clearSearch"
        @change-view="applyView"
        @sync="run('sync')"
        @update="run('update')"
        @setup="setupOpen = true"
      />

      <div
        v-if="selectedSourceId != null || selectedKind != null || selectedStatus != null"
        class="workspace__source-filter"
        role="group"
        aria-label="Active resource filters"
      >
        <div v-if="selectedSourceId != null" class="workspace__filter-chip">
          <span class="gui-tag">Source</span>
          <span class="workspace__source-filter-label">{{ activeSourceLabel }}</span>
          <button
            type="button"
            class="gui-icon-button"
            :aria-label="`Clear source filter ${activeSourceLabel}`"
            @click="clearSourceFilter"
          ><GuiIcon name="close" /></button>
        </div>
        <div v-if="selectedKind != null" class="workspace__filter-chip">
          <span class="gui-tag">Kind</span>
          <span class="workspace__source-filter-label">{{ selectedKindLabel }}</span>
          <button
            type="button"
            class="gui-icon-button"
            :aria-label="`Clear kind filter ${selectedKindLabel}`"
            @click="selectedKind = null"
          ><GuiIcon name="close" /></button>
        </div>
        <div v-if="selectedStatus != null" class="workspace__filter-chip">
          <span class="gui-tag">Status</span>
          <span class="workspace__source-filter-label">{{ selectedStatusLabel }}</span>
          <button
            type="button"
            class="gui-icon-button"
            :aria-label="`Clear status filter ${selectedStatusLabel}`"
            @click="selectedStatus = null"
          ><GuiIcon name="close" /></button>
        </div>
        <button type="button" class="workspace__clear-filters" @click="clearFiltersFromBar">Clear filters</button>
      </div>

      <SourceBrowseHeader
        v-if="mainView === 'resources' && selectedSource != null"
        :key="selectedSource.id"
        :source="selectedSource"
        :label="activeSourceLabel"
        :problem-count="sourceProblemCount"
        :can-remove="canRemoveSelectedSource"
        @show-problems="showSourceProblems"
        @remove="requestSidebarSourceRemoval"
      />

      <p v-if="error || view?.error" class="workspace__error" role="alert">{{ error ?? view?.error }}</p>
      <p v-else-if="view && !setupOpen && (view.stage === 'inventory' || view.stage === 'final') && view.harnesses.length === 0" class="workspace__notice" role="status">
        No supported target harnesses are configured.
      </p>
      <div v-if="view?.latestVersion" class="workspace__notice workspace__release-notice" role="status">
        <span>Agent Marketplace {{ releaseVersionLabel(view.latestVersion) }} is available.</span>
        <UButton
          v-if="updateButtonVisible"
          aria-label="Update now"
          class="gui-button--secondary"
          color="neutral"
          variant="soft"
          :disabled="updateButtonDisabled"
          @click="startUpdate"
        >Update now</UButton>
        <a
          v-else-if="
            updateStatus?.phase === 'fallback' &&
            updateStatus.browserURL &&
            updateStatus.browserURL !== updateStatus.releasePageURL
          "
          :href="updateStatus.browserURL"
          target="_blank"
          rel="noreferrer"
          aria-label="Download disk image"
        >Download disk image</a>
        <a
          v-else-if="updateStatus?.phase === 'fallback' && updateStatus.browserURL"
          :href="updateStatus.browserURL"
          target="_blank"
          rel="noreferrer"
          aria-label="View release"
        >View release</a>
        <a
          v-else-if="!updateAvailable && releaseNotice?.releasePageURL"
          :href="releaseNotice.releasePageURL"
          target="_blank"
          rel="noreferrer"
          aria-label="View release"
        >View release</a>
        <a
          v-else-if="updateStatus?.phase === 'fallback' && updateStatus.releasePageURL"
          :href="updateStatus.releasePageURL"
          target="_blank"
          rel="noreferrer"
          aria-label="View release"
        >View release</a>
        <span v-if="updateStatus?.phase === 'fallback' && updateStatus.moveToApplications">
          Move the app to Applications to enable updates.
        </span>
        <span v-if="updateStatus?.phase === 'fallback' && updateStatus.savedPath">
          Package saved to {{ updateStatus.savedPath }}
        </span>
        <span v-if="updateStatus?.phase === 'complete' && updateStatus.restartRequired">
          Install the package, then restart Agent Marketplace.
        </span>
        <span v-if="updateStatus?.phase === 'complete' && !updateStatus.restartRequired">
          Update complete. Restarting Agent Marketplace.
        </span>
      </div>
      <div v-if="updateRunning" class="workspace__update-progress" role="status">
        <span>{{ updateProgressLabel(updateStatus?.phase) }} · {{ updateStatus?.progress ?? 0 }}%</span>
        <progress aria-label="Update progress" max="100" :value="updateStatus?.progress ?? 0"></progress>
      </div>
      <div v-if="updateStatus?.phase === 'failed'" class="workspace__error workspace__update-error" role="alert">
        <span>The update could not be completed.</span>
        <UButton aria-label="Try update again" class="gui-button--secondary" color="neutral" variant="soft" @click="startUpdate">
          Try again
        </UButton>
      </div>

      <DiagnosticsView
        v-if="mainView === 'diagnostics'"
        :drift="view?.drift ?? ''"
        :discovery-enabled="view?.discoveryEnabled === true"
        :discovery-loading="view?.diagnosticsDiscoveryLoading === true"
        :discovery-error="view?.discoveryError ?? null"
        :discovery-health="view?.diagnosticsDiscoveryHealth ?? []"
        :discovery-failed="discoveryFailed"
        :diagnostics="view?.diagnostics ?? []"
        @retry-discovery="state?.retryDiscovery()"
      />

      <section v-if="mainView === 'resources' && emptyState === 'resources'" class="gui-empty" aria-label="No resources">
        <GuiIcon name="folder" />
        <h2 class="gui-empty__title">No resources yet</h2>
        <p class="gui-empty__body">Add a source to see the skills, commands, and other resources it provides.</p>
        <UButton
          label="Add a source"
          aria-label="Add a source"
          class="gui-button--secondary"
          color="neutral"
          variant="soft"
          @click="addSourceOpen = true"
        />
      </section>
      <p v-else-if="mainView === 'resources' && emptyState === 'search'" class="gui-empty gui-empty--muted">No resources match “{{ activeQuery }}”.</p>
      <p v-else-if="mainView === 'resources' && emptyState === 'filters'" class="gui-empty gui-empty--muted">No resources match these filters.</p>
      <p v-else-if="mainView === 'resources' && emptyState === 'source'" class="gui-empty gui-empty--muted">No resources from {{ activeSourceLabel }}.</p>

      <ResourceList
        v-show="mainView === 'resources' && emptyState == null"
        ref="resourceList"
        :sections="sectionViews"
        :selected-key="selectedKey"
        :name-parts="nameParts"
        :view-settings="viewSettings"
        @toggle-group="toggleGroup"
        @select="select"
        @row-click="selectFromClick"
        @activate="activateRow"
        @move="moveSelection"
      />

      <StatusBar :pending-count="view == null ? null : pendingCount" />

      <div class="gui-toasts">
        <Transition name="gui-toast-fade">
          <div v-if="view?.operation || view?.pendingAction" class="gui-toast gui-toast--progress" role="status" aria-live="polite">
            <span class="gui-toast__spinner" aria-hidden="true" />
            <div class="gui-toast__body">
              <p class="gui-toast__title">{{ progressTitle }}</p>
              <p v-if="operationDetail(view.phase) !== ''" class="gui-toast__detail">{{ operationDetail(view.phase) }}</p>
            </div>
            <span class="gui-toast__bar" aria-hidden="true" />
          </div>
        </Transition>
        <TransitionGroup tag="ul" name="gui-toast-fade" class="gui-toasts__list" aria-live="polite" aria-label="Notifications">
          <li
            v-for="n in view?.notifications"
            :key="n.id"
            class="gui-toast gui-toast--notification"
            :class="`gui-toast--${notificationPresentation(n).tone}`"
          >
            <GuiIcon :name="notificationPresentation(n).icon" class="gui-toast__icon" />
            <span class="gui-toast__title">{{ n.message }}</span>
            <button
              v-if="notificationPresentation(n).tone === 'warning' || notificationPresentation(n).tone === 'danger'"
              type="button"
              class="gui-toast__action"
              @click="showDiagnostics"
            >View diagnostics</button>
          </li>
        </TransitionGroup>
      </div>
    </div>

    <div
      v-if="!inspectorHidden && !inspectorOverlay"
      class="gui-pane-resize gui-pane-resize--inspector"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize inspector"
      :aria-valuenow="inspectorWidth"
      :aria-valuemin="paneBounds.inspector.min"
      :aria-valuemax="paneBounds.inspector.max"
      tabindex="0"
      @keydown="resizePaneFromKeyboard('inspector', $event)"
      @pointerdown="startPaneResize('inspector', $event)"
      @pointermove="movePaneResize"
      @pointerup="stopPaneResize"
      @pointercancel="stopPaneResize"
    />

    <Inspector
      ref="inspector"
      :folded="inspectorHidden"
      :overlay="inspectorOverlay"
      :inert="inspectorHidden"
      :selected="selected"
      :registry-label="selectedRegistryLabel"
      :action-disabled="!ready || configuration?.editable !== true || busy || resourceActionOpen || view?.resourceAction != null"
      :action-busy="resourceActionBusy"
      @open-resource-action="openResourceAction"
      @open-inspection="openInspection"
      @select-row="selectPrerequisiteRow"
    />

    <div
      v-if="inspectorOverlayOpen"
      class="gui-scrim"
      aria-hidden="true"
      @click="dismissOverlays"
    />

    <SettingsWindow
      v-if="state"
      v-model:open="settingsOpen"
      :tab="settingsTab"
      :controller="state"
      :reveal-request="sourceRevealRequest"
      @add-source="addSourceOpen = true"
    />
    <AddSourceModal v-if="state" v-model:open="addSourceOpen" :controller="state" />
    <FirstRun v-if="state" v-model:open="setupOpen" :controller="state" @cancel="onSetupCancel" />
    <Confirmations v-if="state" v-model:quit-open="quitOpen" :controller="state" @cancelled="updateQuitCancelled" />
    <ResourceActions v-if="state" v-model:open="resourceActionOpen" :controller="state" />
    <ResourceInspection v-if="state" v-model:open="inspectionOpen" :controller="state" />
  </div>
</template>
