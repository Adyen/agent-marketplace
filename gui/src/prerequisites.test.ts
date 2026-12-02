// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { event, fakeClient, mountWorkspace, row, snapshot, tick } from './test-support'

describe('resource prerequisites', () => {
  // spec: gui-shell/implied-and-unmet-rows-display-inline-prerequisite-badges
  // spec: gui-shell/inspector-displays-requires-and-required-by-sections
  it('marks affected rows and displays ordered, plain-text prerequisite details', async () => {
    const { client, push } = fakeClient()
    const consumerID = 'row-consumer'
    const helperID = 'row-helper'
    const consumer = row('consumer', {
      id: consumerID,
      hasUnmetPrerequisites: true,
      requires: [
        { kind: 'skill', name: 'direct', state: 'met' },
        { kind: 'skill', name: 'helper', state: 'implied', rowId: helperID },
        { kind: 'skill', name: 'preview', state: 'preview' },
        { kind: 'skill', name: 'excluded', state: 'excluded' },
        { kind: 'skill', name: 'missing', state: 'unmet', hint: 'https://***@registry.example/repo.git' },
      ],
    })
    const helper = row('helper', {
      id: helperID,
      implied: true,
      requiredBy: [{ kind: 'skill', name: 'consumer', rowId: consumerID }],
    })
    const preview = row('preview', { id: 'row-preview' })
    const unrelated = row('unrelated', { id: 'row-unrelated' })
    const malformed = row('malformed', { id: 'row-malformed', group: 'malformed', status: 'malformed: invalid requires' })
    const { wrapper } = mountWorkspace(client)
    push(event({
      sequence: 1,
      payload: snapshot([consumer, helper, preview, unrelated, malformed]),
    }))
    await tick()

    const option = (id: string) => wrapper.get(`#row-${id}`)
    expect(option(consumerID).findAll('.workspace__name-cell .gui-tag').map((tag) => tag.text())).toContain('Unmet req')
    expect(option(helperID).findAll('.workspace__name-cell .gui-tag').map((tag) => tag.text())).toContain('Req')
    expect(option('row-preview').findAll('.workspace__name-cell .gui-tag')).toHaveLength(0)
    expect(option('row-unrelated').findAll('.workspace__name-cell .gui-tag')).toHaveLength(0)

    await option(consumerID).trigger('click')
    await tick()
    const requires = wrapper.get('section[aria-label="Requires"]')
    expect(requires.findAll('.gui-inspector__prerequisite-status').map((badge) => badge.text())).toEqual([
      'met', 'implied', 'preview', 'excluded', 'unmet',
    ])
    expect(requires.text()).toContain('https://***@registry.example/repo.git')
    expect(requires.find('a').exists()).toBe(false)
    expect(requires.findAll('button').some((button) => button.text().includes('missing'))).toBe(false)

    await option(helperID).trigger('click')
    await tick()
    const requiredBy = wrapper.get('section[aria-label="Required by"]')
    expect(requiredBy.text()).toContain('consumer')
    expect(requiredBy.find('button').text()).toBe('consumer')

    await option('row-malformed').trigger('click')
    await tick()
    expect(wrapper.find('section[aria-label="Requires"]').exists()).toBe(false)
    expect(wrapper.find('section[aria-label="Required by"]').exists()).toBe(false)
  })

  // spec: gui-shell/clicking-a-prerequisite-or-dependent-jumps-to-that-resource
  it('reveals a filtered target, selects and focuses it, and preserves other folded groups', async () => {
    const { client, push } = fakeClient()
    const parent = row('parent', {
      id: 'parent',
      requires: [{ kind: 'skill', name: 'target', state: 'met', rowId: 'target' }],
    })
    const target = row('target', {
      id: 'target',
      group: 'pending',
      status: 'pending verification',
    })
    const unrelated = row('unrelated', { group: 'available', status: 'available' })
    const { wrapper } = mountWorkspace(client)
    push(event({ sequence: 1, payload: snapshot([parent, target, unrelated]) }))
    await tick()

    const pending = wrapper.get('button[aria-label="Pending sync"]')
    const available = wrapper.get('button[aria-label="Available"]')
    await pending.trigger('click')
    await available.trigger('click')
    expect(pending.attributes('aria-expanded')).toBe('false')
    expect(available.attributes('aria-expanded')).toBe('false')

    await wrapper.get('#row-parent').trigger('click')
    await tick()
    await wrapper.get('button[aria-label="Search"]').trigger('click')
    await wrapper.get('input[aria-label="Search resources"]').setValue('parent')
    await tick()
    expect(wrapper.findAll('[role="option"]').map((option) => option.attributes('id'))).toEqual(['row-parent'])

    await wrapper.get('section[aria-label="Requires"] button').trigger('click')
    await tick()
    const selected = wrapper.get('[role="option"][aria-selected="true"]')
    expect(selected.attributes('id')).toBe('row-target')
    expect(selected.element).toBe(document.activeElement)
    expect(wrapper.get('button[aria-label="Pending sync"]').attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('button[aria-label="Available"]').attributes('aria-expanded')).toBe('false')
  })
})
