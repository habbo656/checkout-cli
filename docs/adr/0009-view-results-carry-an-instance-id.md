# Results of asynchronous work carry the ID of their view instance

Views start git and HTTP work in the background, and results can arrive after the user has left the view. Each opened view therefore gets an ID that is never reused, all its results are wrapped with that ID, and the menu drops everything that does not belong to the active instance. Without this, a late result could end up in a newly opened view of the same kind.

## Consequences

Every command a view issues must be wrapped. Dropping a result does not stop the work; each view has to cancel or finish its own work when it is closed.
