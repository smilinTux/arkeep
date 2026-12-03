-- Migration: 000059_destination_probe_results
-- destinations.probe_results holds the latest destination capability probe
-- (POST /api/v1/destinations/{id}/probe) of each credential role, as a JSON
-- object keyed by role: {"backup": {...}}. "" until the first probe. Written
-- only by DestinationRepository.SetProbeResult.
ALTER TABLE destinations ADD COLUMN probe_results TEXT NOT NULL DEFAULT '';
