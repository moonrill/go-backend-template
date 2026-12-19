INSERT INTO users (id, email, full_name, role, created_at, updated_at)
SELECT ('00000000-0000-4000-8000-' || lpad(i::text, 12, '0'))::uuid,
       'fixture-' || i || '@example.test',
       'Fixture User ' || i, 'user',
       timestamptz '2025-01-01 00:00:00+00' + i * interval '1 second',
       timestamptz '2025-01-01 00:00:00+00' + i * interval '1 second'
FROM generate_series(1, $1::integer) AS ids(i)
ON CONFLICT DO NOTHING;
