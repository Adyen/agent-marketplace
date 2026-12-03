package store

const AssessedModerationColumns = `,
 COALESCE(rm.rejected, FALSE),
 CASE WHEN rm.accepted_content_digest=rr.content_digest AND EXISTS (
   SELECT 1 FROM current_resource_occurrences current_occurrence
   WHERE current_occurrence.marketplace_id=rr.marketplace_id AND current_occurrence.registry_id=rr.registry_id
     AND current_occurrence.kind=rr.kind AND current_occurrence.name=rr.name
     AND current_occurrence.content_digest=rr.content_digest
 ) THEN rm.accepted_evidence_digest END`

const AssessedCatalogVersionColumn = `, (SELECT version FROM catalog_versions WHERE singleton=1)`

const AssessedModerationJoin = `
 LEFT JOIN resource_moderation rm ON rm.marketplace_id=rr.marketplace_id AND rm.registry_id=rr.registry_id
   AND rm.kind=rr.kind AND rm.name=rr.name`

const CatalogModerationRejection = `EXISTS (SELECT 1 FROM resource_moderation rm
 WHERE rm.marketplace_id=p.marketplace_id AND rm.registry_id=p.registry_id
   AND rm.kind=p.kind AND rm.name=p.name AND rm.rejected)`
