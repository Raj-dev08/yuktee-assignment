
INSERT INTO leads (id, status, details)
VALUES
    ('lead-1', 'available', NULL),
    ('lead-2', 'available', NULL),
    ('lead-3', 'available', NULL),
    ('lead-4', 'available', NULL),
    ('lead-5', 'available', NULL),
    ('lead-6', 'available', NULL),
    ('lead-7', 'available', NULL),
    ('lead-8', 'available', NULL),
    ('lead-9', 'available', NULL),
    ('lead-10', 'available', NULL)
ON CONFLICT (id) DO NOTHING;