-- Van load → Fleet trip link. When a van load uses a van from the Fleet pool,
-- the Distribution desk books a Fleet trip and keeps that trip's id here, so
-- moving or cancelling the trip later finds it directly instead of searching
-- Fleet trips by purpose text. Empty when no trip is booked. Additive and
-- re-runnable; the column mirrors doc->>'fleetTripRef'.
ALTER TABLE dms_van_loads ADD COLUMN IF NOT EXISTS fleet_trip_ref TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS dms_van_loads_fleet_trip_ref_idx
    ON dms_van_loads (fleet_trip_ref) WHERE fleet_trip_ref <> '';
