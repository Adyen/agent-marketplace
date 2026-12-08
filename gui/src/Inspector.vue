<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Row } from './controller'
import GuiIcon, { type IconName } from './GuiIcon.vue'
import { kindName, scopeLabel } from './grouping'

const props = defineProps<{
  folded: boolean
  selected: Row | null
  actionDisabled: boolean
  actionBusy: boolean
  overlay: boolean
  registryLabel: string | null
}>()

const emit = defineEmits<{
  openResourceAction: [row: Row]
  openInspection: [row: Row]
  selectRow: [rowId: string]
}>()

type ButtonRef = { $el: HTMLElement } | HTMLElement | null
const openResourceButton = ref<{ $el: HTMLElement } | null>(null)
const resourceActionButton = ref<ButtonRef>(null)

const resourceActionVerbs: Partial<Record<Row['resourceAction'], string>> = {
  install: 'Install',
  remove: 'Uninstall',
  exclude: 'Exclude',
  restore: 'Restore',
}

const resourceActionIcons: Partial<Record<Row['resourceAction'], IconName>> = {
  install: 'plus',
  remove: 'minus',
  exclude: 'minus',
  restore: 'plus',
}

const resourceActionVerb = computed(() => resourceActionVerbs[props.selected?.resourceAction ?? 'none'] ?? '')

const resourceActionLabel = computed(() => (resourceActionVerb.value ? `${resourceActionVerb.value} resource` : 'Action'))

const resourceActionIcon = computed<IconName>(() => resourceActionIcons[props.selected?.resourceAction ?? 'none'] ?? 'plus')

const resourceActionDanger = computed(() => props.selected?.resourceAction === 'remove' || props.selected?.resourceAction === 'exclude')

const statusTone = computed(() => (props.selected?.status === 'enabled' || props.selected?.status === 'installed' ? 'signal' : 'warning'))

defineExpose({
  focusOpenResource: () => openResourceButton.value?.$el.focus(),
  focusResourceAction(): boolean {
    const button = resourceActionButton.value
    const element = button instanceof HTMLElement ? button : button?.$el
    if (!(element instanceof HTMLButtonElement) || element.disabled) {
      return false
    }
    element.focus()
    return true
  },
})
</script>

<template>
  <aside
    aria-label="Detail"
    class="workspace__detail gui-inspector"
    :class="{ 'gui-inspector--overlay': overlay && !folded, 'gui-inspector--folded': folded }"
  >
    <header class="gui-inspector__header">
      <div class="gui-pane-title">Details</div>
    </header>
    <div class="gui-inspector__body">
      <section class="gui-inspector__section">
        <template v-if="selected">
          <div :key="selected.id" class="gui-inspector__resource">
            <div class="gui-inspector__head">
              <div class="gui-inspector__heading">
                <p class="gui-caps gui-inspector__eyebrow">{{ kindName(selected.kind) }}</p>
                <h2 class="gui-inspector__title mono">{{ selected.displayName }}</h2>
              </div>
            </div>
            <p class="gui-inspector__description">{{ selected.description }}</p>
            <dl>
              <dt>Registry</dt>
              <dd class="mono">{{ registryLabel ?? selected.registry }}</dd>
              <dt>Scope</dt>
              <dd>{{ scopeLabel[selected.scope] ?? selected.scope }}</dd>
              <dt>Status</dt>
              <dd><span class="gui-dot" :class="`gui-dot--${statusTone}`" aria-hidden="true" />{{ selected.status }}</dd>
            </dl>
            <div class="gui-inspector__actions">
              <UButton
                v-if="selected.inspectable || selected.installedFiles"
                ref="openResourceButton"
                aria-label="Open resource"
                class="gui-inspector__action"
                color="neutral"
                variant="outline"
                @click="emit('openInspection', selected)"
              >
                <GuiIcon name="file" />
                Open resource
              </UButton>
              <UButton
                v-if="selected.resourceAction !== 'none'"
                ref="resourceActionButton"
                :aria-label="resourceActionLabel"
                class="gui-inspector__action"
                :class="{ 'gui-button--busy': actionBusy, 'gui-button--danger': resourceActionDanger }"
                :aria-busy="actionBusy"
                color="neutral"
                variant="outline"
                :disabled="actionDisabled"
                @click="emit('openResourceAction', selected)"
              >
                <span v-if="actionBusy" class="gui-toast__spinner gui-inspector__action-spinner" aria-hidden="true" />
                <GuiIcon v-else :name="resourceActionIcon" />
                {{ resourceActionVerb }}
              </UButton>
            </div>
          </div>
          <section v-if="selected.requires.length > 0" aria-label="Requires" class="gui-inspector__section">
            <h3 class="gui-caps">Requires</h3>
            <ul class="gui-inspector__prerequisite-list">
              <li v-for="(requirement, index) in selected.requires" :key="`${requirement.kind}/${requirement.name}/${index}`">
                <div class="gui-inspector__prerequisite">
                  <span>{{ kindName(requirement.kind) }}</span>
                  <button
                    v-if="requirement.rowId"
                    type="button"
                    class="gui-inspector__prerequisite-link mono"
                    @click="emit('selectRow', requirement.rowId)"
                  >{{ requirement.name }}</button>
                  <span v-else class="gui-inspector__prerequisite-name mono">{{ requirement.name }}</span>
                  <span class="gui-tag gui-inspector__prerequisite-status">{{ requirement.state }}</span>
                </div>
                <p v-if="requirement.hint" class="gui-inspector__prerequisite-hint">{{ requirement.hint }}</p>
              </li>
            </ul>
          </section>
          <section v-if="selected.requiredBy.length > 0" aria-label="Required by" class="gui-inspector__section">
            <h3 class="gui-caps">Required by</h3>
            <ul class="gui-inspector__prerequisite-list">
              <li v-for="(dependent, index) in selected.requiredBy" :key="`${dependent.kind}/${dependent.name}/${index}`">
                <div class="gui-inspector__prerequisite">
                  <span>{{ kindName(dependent.kind) }}</span>
                  <button
                    v-if="dependent.rowId"
                    type="button"
                    class="gui-inspector__prerequisite-link mono"
                    @click="emit('selectRow', dependent.rowId)"
                  >{{ dependent.name }}</button>
                  <span v-else class="gui-inspector__prerequisite-name mono">{{ dependent.name }}</span>
                </div>
              </li>
            </ul>
          </section>
        </template>
        <div v-else class="gui-inspector__empty">
          <GuiIcon name="file" />
          <p>Select a resource to inspect it.</p>
        </div>
      </section>
    </div>
  </aside>
</template>
