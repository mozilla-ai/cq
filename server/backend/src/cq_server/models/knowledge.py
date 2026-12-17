"""Pydantic schemas for /knowledge routes."""

from typing import Any

from cq.models import Context, FlagReason, Insight, KnowledgeUnit
from pydantic import BaseModel, Field, model_validator


class FlagRequest(BaseModel):
    """Request body for flagging a knowledge unit."""

    reason: FlagReason
    duplicate_of: str | None = Field(default=None, pattern=r"^ku_[0-9a-f]{32}$")

    @model_validator(mode="after")
    def _validate_duplicate_requires_reference(self) -> "FlagRequest":
        """Reject a duplicate flag without a reference so it fails as 422, not 500."""
        if self.reason is FlagReason.DUPLICATE and not self.duplicate_of:
            raise ValueError("duplicate_of is required when reason is 'duplicate'")
        return self


class KnowledgeUnitList(BaseModel):
    """Unpaginated collection envelope for knowledge unit listings.

    NOTE: List is the unpaginated shape (``{data: [...]}``); cursor-paginated
    endpoints use a separate ``Page`` model. See docs/architecture.md §6.
    """

    data: list[KnowledgeUnit]


class ProposeRequest(BaseModel):
    """Request body for proposing a new knowledge unit."""

    domains: list[str] = Field(min_length=1)
    insight: Insight
    context: Context = Field(default_factory=Context)
    extensions: dict[str, Any] | None = None
    created_by: str = ""


class StatsResponse(BaseModel):
    """Response body for store statistics.

    Field names follow the canonical ``StoreStats`` wire vocabulary shared
    with the SDK clients; renaming them is a breaking wire change.

    NOTE: ``confidence_distribution`` covers the units this store reports to
    the caller (their private/org tier), not the public commons. Clients merge
    it with their local distribution and label the combined scope accordingly.
    """

    total_count: int
    tier_counts: dict[str, int]
    domain_counts: dict[str, int]
    confidence_distribution: dict[str, int]
