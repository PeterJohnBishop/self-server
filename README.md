# self-server

To update:

```bash
# push the update to DockerHub
docker login
docker build -t peterjbishop/go-ws-api:v1 .
docker push peterjbishop/go-ws-api:v1

# connect to the server
ssh svr

# gin api service is defined as:
go-api:
    image: peterjbishop/go-ws-api:vX.X
    container_name: go-api
    restart: unless-stopped
    environment:
      - GIN_MODE=release
    networks:
      - internal_net
```

After updates:

```bash
docker build -t peterjbishop/go-ws-api:vX.X .
docker push peterjbishop/go-ws-api:vX.X 

# UPDATE THE DOCKERFILE ON THE SERVER!!!!

docker compose pull go-api && docker compose up -d go-api
```
