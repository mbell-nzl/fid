DROP TABLE epic_task_merge_observations;
DROP TABLE epic_task_merge_attempts;
DELETE FROM workflow_transitions WHERE workflow_id='task-default' AND (from_state='in_epic' OR to_state='in_epic');
DELETE FROM workflow_states WHERE workflow_id='task-default' AND state='in_epic';
